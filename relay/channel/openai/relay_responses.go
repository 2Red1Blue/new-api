package openai

import (
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

func OaiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	// read response body
	var responsesResponse dto.OpenAIResponsesResponse
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	err = common.Unmarshal(responseBody, &responsesResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if oaiError := responsesResponse.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		return nil, types.WithOpenAIError(*oaiError, resp.StatusCode)
	}

	info.ObserveResponseModel(responsesResponse.Model)
	responseBody = rewriteSGLangResponsesCreatedAt(info, responseBody, "created_at", responsesResponse.CreatedAt)

	// 写入新的 response body
	service.IOCopyBytesGracefully(c, resp, responseBody)

	// compute usage
	usage := &dto.Usage{}
	service.ApplyResponsesUsage(usage, responsesResponse.Usage)
	// Count actual tool invocations from Output (not tool declarations).
	for _, output := range responsesResponse.Output {
		switch output.Type {
		case dto.BuildInCallWebSearchCall:
			info.CountBillableToolCall(dto.BuildInCallWebSearchCall, "")
		case dto.BuildInCallFileSearchCall:
			info.CountBillableToolCall(dto.BuildInCallFileSearchCall, "")
		case dto.BuildInCallFunctionCall:
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, output.Name)
		}
	}
	info.ApplyVendorToolUsage(responseBody)

	imageCounter := &relaycommon.ImageGenerationCallCounter{}
	for i := range responsesResponse.Output {
		imageCounter.Observe(&responsesResponse.Output[i], &i)
	}
	imageCounter.Commit(info)

	return usage, nil
}

func OaiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, common.LogText("invalid response or response body"))
		return nil, types.NewError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse)
	}

	defer service.CloseResponseBodyGracefully(resp)

	accumulator := service.NewResponsesUsageAccumulator(info)
	var streamErr *types.NewAPIError
	var pendingEvents []responsesStreamEvent
	forwarded := false

	flushPendingEvents := func() error {
		for _, event := range pendingEvents {
			if err := helper.ResponseChunkData(c, event.response, event.data); err != nil {
				return err
			}
			forwarded = true
		}
		pendingEvents = nil
		return nil
	}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		var streamResponse dto.ResponsesStreamResponse
		if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal stream response: %s", err.Error()))
			sr.Error(err)
			return
		}
		if streamResponse.Response != nil {
			data = string(rewriteSGLangResponsesCreatedAt(info, []byte(data), "response.created_at", streamResponse.Response.CreatedAt))
		}
		accumulator.Observe(&streamResponse, common.StringToByteSlice(data))

		// Hold early lifecycle events so an upstream failure can be retried before
		// the client receives any part of this response.
		if isResponsesStreamFailureEvent(streamResponse) {
			streamErr = responsesStreamFailureError(streamResponse)
			if forwarded || responseWriterStarted(c) {
				types.ErrOptionWithSkipRetry()(streamErr)
				if err := flushPendingEvents(); err != nil {
					sr.Error(err)
				} else if err := helper.ResponseChunkData(c, streamResponse, data); err != nil {
					sr.Error(err)
				}
			}
			sr.Stop(streamErr)
			return
		}
		if !forwarded && isResponsesStreamEarlyLifecycleEvent(streamResponse.Type) {
			pendingEvents = append(pendingEvents, responsesStreamEvent{response: streamResponse, data: data})
			return
		}
		if err := flushPendingEvents(); err != nil {
			sr.Stop(err)
			return
		}
		if err := helper.ResponseChunkData(c, streamResponse, data); err != nil {
			sr.Stop(err)
			return
		}
		forwarded = true
		if (streamResponse.Type == "response.completed" || streamResponse.Type == "response.done") &&
			streamResponse.Response != nil && info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) {
			sr.Done()
		}
	})

	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	info.StreamStatus.RequireTerminal()
	if streamErr != nil {
		return nil, streamErr
	}
	if info.StreamStatus.EndReason == relaycommon.StreamEndReasonEOF &&
		info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeUnknown) {
		streamErr = responsesStreamClosedBeforeCompletedError()
		if forwarded || responseWriterStarted(c) {
			types.ErrOptionWithSkipRetry()(streamErr)
			if err := flushPendingEvents(); err != nil {
				info.StreamStatus.RecordError(err.Error())
			} else {
				streamResponse, data := responsesStreamClosedBeforeCompletedEvent(streamErr)
				if err := helper.ResponseChunkData(c, streamResponse, data); err != nil {
					info.StreamStatus.RecordError(err.Error())
				}
			}
			info.StreamStatus.MarkFailed(string(streamErr.GetErrorCode()), string(streamErr.GetErrorType()), streamErr.StatusCode)
		}
		return nil, streamErr
	}
	if err := flushPendingEvents(); err != nil {
		info.StreamStatus.RecordError(err.Error())
	}
	return accumulator.Finish(), nil
}

func rewriteSGLangResponsesCreatedAt(info *relaycommon.RelayInfo, payload []byte, path string, createdAt dto.IntValue) []byte {
	if info.GetChannelType() != constant.ChannelTypeSGLang || !ojson.GetBytes(payload, path).Exists() {
		return payload
	}
	patched, err := ojson.SetBytes(payload, path, int(createdAt))
	if err != nil {
		return payload
	}
	return patched
}

type responsesStreamEvent struct {
	response dto.ResponsesStreamResponse
	data     string
}

func isResponsesStreamFailureEvent(event dto.ResponsesStreamResponse) bool {
	if event.Type == "response.error" {
		return true
	}
	// A response.failed event with the protocol status is a terminal result,
	// not a transport failure. Forward and settle it so clients receive the
	// upstream outcome and accounting retains any reported usage. Keep the
	// older retry path for malformed early failures that omit the status.
	if event.Type != "response.failed" {
		return false
	}
	var status string
	if event.Response != nil {
		_ = common.Unmarshal(event.Response.Status, &status)
	}
	return status != "failed"
}

func isResponsesStreamEarlyLifecycleEvent(eventType string) bool {
	return eventType == "response.created" || eventType == "response.in_progress"
}

func responsesStreamFailureError(streamResponse dto.ResponsesStreamResponse) *types.NewAPIError {
	if streamResponse.Response != nil {
		if oaiErr := streamResponse.Response.GetOpenAIError(); oaiErr != nil && oaiErr.Type != "" {
			return types.WithOpenAIError(*oaiErr, http.StatusInternalServerError)
		}
	}
	return types.NewOpenAIError(fmt.Errorf("responses stream error: %s", streamResponse.Type), types.ErrorCodeBadResponse, http.StatusInternalServerError)
}

func responsesStreamClosedBeforeCompletedError() *types.NewAPIError {
	return types.NewOpenAIError(fmt.Errorf("responses stream closed before response.completed"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
}

func responsesStreamClosedBeforeCompletedEvent(streamErr *types.NewAPIError) (dto.ResponsesStreamResponse, string) {
	streamResponse := dto.ResponsesStreamResponse{
		Type: "response.failed",
		Response: &dto.OpenAIResponsesResponse{
			Status: []byte(`"failed"`),
			Error:  streamErr.ToOpenAIError(),
		},
	}
	data, err := common.Marshal(streamResponse)
	if err != nil {
		return streamResponse, `{"type":"response.failed"}`
	}
	return streamResponse, string(data)
}

func responseWriterStarted(c *gin.Context) bool {
	return c != nil && c.Writer != nil && c.Writer.Written()
}
