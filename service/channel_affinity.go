package service

import (
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/samber/hot"
)

const (
	ginKeyChannelAffinityCacheKey         = "channel_affinity_cache_key"
	ginKeyChannelAffinityTTLSeconds       = "channel_affinity_ttl_seconds"
	ginKeyChannelAffinityMeta             = "channel_affinity_meta"
	ginKeyChannelAffinityLogInfo          = "channel_affinity_log_info"
	ginKeyChannelAffinitySkipRetry        = "channel_affinity_skip_retry_on_failure"
	ginKeyChannelAffinityBreakUnavailable = "channel_affinity_break_on_unavailable"
	ginKeyChannelAffinityBreakRateLimit   = "channel_affinity_break_on_rate_limit"
	// 当前请求实际选中的真实分组（auto 场景下不同于 meta.UsingGroup）
	ginKeyChannelAffinityRealGroup         = "channel_affinity_real_group"
	ginKeyChannelAffinityOriginalChannelID = "channel_affinity_original_channel_id"
	ginKeyChannelAffinityRetryOffset       = "channel_affinity_retry_offset"

	// binding cache 升为 v2：值从 int 改为 ChannelAffinityBinding struct
	channelAffinityCacheNamespace                = "new-api:channel_affinity:v2"
	channelAffinityStateCacheNamespace           = "new-api:channel_affinity_state:v1"
	channelAffinityFailureRecorderCacheNamespace = "new-api:channel_affinity_failure_recorder:v1"
	channelAffinityUsageCacheStatsNamespace      = "new-api:channel_affinity_usage_cache_stats:v1"

	// 连续失败 N 个请求后触发渠道迁移
	channelAffinityFailThreshold      = 4
	channelAffinityFailureRecorderTTL = 24 * time.Hour
	// 同一当前绑定找不到替代渠道后的冷却时间，避免频繁查找
	channelAffinityCooldownDuration = 2 * time.Minute
)

var (
	channelAffinityCacheOnce sync.Once
	channelAffinityCache     *cachex.HybridCache[ChannelAffinityBinding]

	channelAffinityStateCacheOnce sync.Once
	channelAffinityStateCache     *cachex.HybridCache[ChannelAffinityState]

	channelAffinityFailureRecorderCacheOnce sync.Once
	channelAffinityFailureRecorderCache     *cachex.HybridCache[ChannelAffinityFailureRecorder]

	channelAffinityUsageCacheStatsOnce  sync.Once
	channelAffinityUsageCacheStatsCache *cachex.HybridCache[ChannelAffinityUsageCacheCounters]

	channelAffinityRegexCache sync.Map // map[string]*regexp.Regexp

	channelAffinityStateLocks [64]sync.Mutex
)

type channelAffinityMeta struct {
	CacheKey         string
	TTLSeconds       int
	RuleName         string
	SkipRetry        bool
	BreakUnavailable bool
	BreakRateLimit   bool
	IncludeModelName bool
	ParamTemplate    map[string]any
	KeySourceType    string
	KeySourceKey     string
	KeySourcePath    string
	KeyHint          string
	KeyFingerprint   string
	UsingGroup       string
	ModelName        string
	RequestPath      string
}

// ChannelAffinityBinding 存储渠道亲和性绑定，包含渠道 ID 和实际选中的真实分组
type ChannelAffinityBinding struct {
	ChannelID int    `json:"channel_id"`
	RealGroup string `json:"real_group"`
}

// ChannelAffinityState 记录渠道亲和性失败状态，用于跨请求迁移
type ChannelAffinityState struct {
	FailCount           int                            `json:"fail_count"`
	LastFailedChannelID int                            `json:"last_failed_channel_id"`
	CooldownUntil       int64                          `json:"cooldown_until"`
	LastSwitchAt        int64                          `json:"last_switch_at"`
	FailureRecords      []ChannelAffinityFailureRecord `json:"failure_records,omitempty"`
	// 同一请求只记一次失败，防止单请求内多次重试污染跨请求计数
	LastRequestID string `json:"last_request_id,omitempty"`
}

// ChannelAffinityFailureRecorder keeps recent distinct failure records longer than the
// routing state TTL so operators can inspect migrations after the binding expires.
type ChannelAffinityFailureRecorder struct {
	Records              []ChannelAffinityFailureRecord `json:"records,omitempty"`
	UpdatedAtUnixSeconds int64                          `json:"updated_at_unix_seconds,omitempty"`
}

// ChannelAffinityFailureRecord is a compact flight recorder entry for channel affinity migrations.
type ChannelAffinityFailureRecord struct {
	RequestID            string          `json:"request_id,omitempty"`
	Reason               string          `json:"reason,omitempty"`
	StatusCode           int             `json:"status_code,omitempty"`
	ErrorCode            types.ErrorCode `json:"error_code,omitempty"`
	ErrorType            types.ErrorType `json:"error_type,omitempty"`
	MessagePreview       string          `json:"message_preview,omitempty"`
	FailedChannelID      int             `json:"failed_channel_id,omitempty"`
	BoundChannelID       int             `json:"bound_channel_id,omitempty"`
	FailCount            int             `json:"fail_count,omitempty"`
	ModelName            string          `json:"model_name,omitempty"`
	UsingGroup           string          `json:"using_group,omitempty"`
	RealGroup            string          `json:"real_group,omitempty"`
	KeyFingerprint       string          `json:"key_fingerprint,omitempty"`
	ExcludedChannelIDs   []int           `json:"excluded_channel_ids,omitempty"`
	UpstreamInsufficient bool            `json:"upstream_insufficient,omitempty"`
	CreatedAtUnixSeconds int64           `json:"created_at_unix_seconds,omitempty"`
}

type ChannelAffinityStatsContext struct {
	RuleName       string
	UsingGroup     string
	KeyFingerprint string
	TTLSeconds     int64
}

const (
	cacheTokenRateModeCachedOverPrompt           = "cached_over_prompt"
	cacheTokenRateModeCachedOverPromptPlusCached = "cached_over_prompt_plus_cached"
	cacheTokenRateModeMixed                      = "mixed"
)

type ChannelAffinityCacheStats struct {
	Enabled       bool           `json:"enabled"`
	Total         int            `json:"total"`
	Unknown       int            `json:"unknown"`
	ByRuleName    map[string]int `json:"by_rule_name"`
	CacheCapacity int            `json:"cache_capacity"`
	CacheAlgo     string         `json:"cache_algo"`
}

func getChannelAffinityCache() *cachex.HybridCache[ChannelAffinityBinding] {
	channelAffinityCacheOnce.Do(func() {
		setting := operation_setting.GetChannelAffinitySetting()
		capacity := setting.MaxEntries
		if capacity <= 0 {
			capacity = 100_000
		}
		defaultTTLSeconds := setting.DefaultTTLSeconds
		if defaultTTLSeconds <= 0 {
			defaultTTLSeconds = 3600
		}

		channelAffinityCache = cachex.NewHybridCache[ChannelAffinityBinding](cachex.HybridCacheConfig[ChannelAffinityBinding]{
			Namespace: cachex.Namespace(channelAffinityCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[ChannelAffinityBinding]{},
			Memory: func() *hot.HotCache[string, ChannelAffinityBinding] {
				return hot.NewHotCache[string, ChannelAffinityBinding](hot.LRU, capacity).
					WithTTL(time.Duration(defaultTTLSeconds) * time.Second).
					WithJanitor().
					Build()
			},
		})
	})
	return channelAffinityCache
}

func getChannelAffinityStateCache() *cachex.HybridCache[ChannelAffinityState] {
	channelAffinityStateCacheOnce.Do(func() {
		setting := operation_setting.GetChannelAffinitySetting()
		capacity := setting.MaxEntries
		if capacity <= 0 {
			capacity = 100_000
		}
		defaultTTLSeconds := setting.DefaultTTLSeconds
		if defaultTTLSeconds <= 0 {
			defaultTTLSeconds = 3600
		}

		channelAffinityStateCache = cachex.NewHybridCache[ChannelAffinityState](cachex.HybridCacheConfig[ChannelAffinityState]{
			Namespace: cachex.Namespace(channelAffinityStateCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[ChannelAffinityState]{},
			Memory: func() *hot.HotCache[string, ChannelAffinityState] {
				return hot.NewHotCache[string, ChannelAffinityState](hot.LRU, capacity).
					WithTTL(time.Duration(defaultTTLSeconds) * time.Second).
					WithJanitor().
					Build()
			},
		})
	})
	return channelAffinityStateCache
}

func getChannelAffinityFailureRecorderCache() *cachex.HybridCache[ChannelAffinityFailureRecorder] {
	channelAffinityFailureRecorderCacheOnce.Do(func() {
		setting := operation_setting.GetChannelAffinitySetting()
		capacity := 100_000
		if setting != nil && setting.MaxEntries > 0 {
			capacity = setting.MaxEntries
		}

		channelAffinityFailureRecorderCache = cachex.NewHybridCache[ChannelAffinityFailureRecorder](cachex.HybridCacheConfig[ChannelAffinityFailureRecorder]{
			Namespace: cachex.Namespace(channelAffinityFailureRecorderCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[ChannelAffinityFailureRecorder]{},
			Memory: func() *hot.HotCache[string, ChannelAffinityFailureRecorder] {
				return hot.NewHotCache[string, ChannelAffinityFailureRecorder](hot.LRU, capacity).
					WithTTL(channelAffinityFailureRecorderTTL).
					WithJanitor().
					Build()
			},
		})
	})
	return channelAffinityFailureRecorderCache
}

func GetChannelAffinityCacheStats() ChannelAffinityCacheStats {
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil {
		return ChannelAffinityCacheStats{
			Enabled:    false,
			Total:      0,
			Unknown:    0,
			ByRuleName: map[string]int{},
		}
	}

	cache := getChannelAffinityCache()
	mainCap, _ := cache.Capacity()
	mainAlgo, _ := cache.Algorithm()

	rules := setting.Rules
	ruleByName := make(map[string]operation_setting.ChannelAffinityRule, len(rules))
	for _, r := range rules {
		name := strings.TrimSpace(r.Name)
		if name == "" {
			continue
		}
		if !r.IncludeRuleName {
			continue
		}
		ruleByName[name] = r
	}

	byRuleName := make(map[string]int, len(ruleByName))
	for name := range ruleByName {
		byRuleName[name] = 0
	}

	keys, err := cache.Keys()
	if err != nil {
		common.SysError(common.LogText("channel affinity cache list keys failed: err=%v", err))
		keys = nil
	}
	total := len(keys)
	unknown := 0
	for _, k := range keys {
		prefix := channelAffinityCacheNamespace + ":"
		if !strings.HasPrefix(k, prefix) {
			unknown++
			continue
		}
		rest := strings.TrimPrefix(k, prefix)
		parts := strings.Split(rest, ":")
		if len(parts) < 2 {
			unknown++
			continue
		}
		ruleName := parts[0]
		rule, ok := ruleByName[ruleName]
		if !ok {
			unknown++
			continue
		}
		if rule.IncludeModelName {
			if len(parts) < 3 {
				unknown++
				continue
			}
		}
		if rule.IncludeUsingGroup {
			minParts := 3
			if rule.IncludeModelName {
				minParts = 4
			}
			if len(parts) < minParts {
				unknown++
				continue
			}
		}
		byRuleName[ruleName]++
	}

	return ChannelAffinityCacheStats{
		Enabled:       setting.Enabled,
		Total:         total,
		Unknown:       unknown,
		ByRuleName:    byRuleName,
		CacheCapacity: mainCap,
		CacheAlgo:     mainAlgo,
	}
}

func ClearChannelAffinityCacheAll() int {
	cache := getChannelAffinityCache()
	keys, err := cache.Keys()
	if err != nil {
		common.SysError(common.LogText("channel affinity cache list keys failed: err=%v", err))
		keys = nil
	}
	if len(keys) > 0 {
		if _, err := cache.DeleteMany(keys); err != nil {
			common.SysError(common.LogText("channel affinity cache delete many failed: err=%v", err))
		}
	}
	return len(keys)
}

func ClearChannelAffinityCacheByRuleName(ruleName string) (int, error) {
	ruleName = strings.TrimSpace(ruleName)
	if ruleName == "" {
		return 0, common.NewMessage("rule_name cannot be empty")
	}

	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil {
		return 0, common.NewMessage("Channel affinity settings are not initialized")
	}

	var matchedRule *operation_setting.ChannelAffinityRule
	for i := range setting.Rules {
		r := &setting.Rules[i]
		if strings.TrimSpace(r.Name) != ruleName {
			continue
		}
		matchedRule = r
		break
	}
	if matchedRule == nil {
		return 0, common.NewMessage("Unknown rule name")
	}
	if !matchedRule.IncludeRuleName {
		return 0, common.NewMessage("This rule does not have include_rule_name enabled, so its cache cannot be cleared by rule")
	}

	cache := getChannelAffinityCache()
	deleted, err := cache.DeleteByPrefix(ruleName)
	if err != nil {
		common.SysError(common.LogText("channel affinity cache delete many failed: err=%v", err))
		return 0, common.NewMessage("Network connection failed or server not responding")
	}
	return deleted, nil
}

func matchAnyRegexCached(patterns []string, s string) bool {
	if len(patterns) == 0 || s == "" {
		return false
	}
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		re, ok := channelAffinityRegexCache.Load(pattern)
		if !ok {
			compiled, err := regexp.Compile(pattern)
			if err != nil {
				continue
			}
			re = compiled
			channelAffinityRegexCache.Store(pattern, re)
		}
		if re.(*regexp.Regexp).MatchString(s) {
			return true
		}
	}
	return false
}

func matchAnyIncludeFold(patterns []string, s string) bool {
	if len(patterns) == 0 || s == "" {
		return false
	}
	sLower := strings.ToLower(s)
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.Contains(sLower, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

func extractChannelAffinityValue(c *gin.Context, src operation_setting.ChannelAffinityKeySource) string {
	switch src.Type {
	case "context_int":
		if src.Key == "" {
			return ""
		}
		v := c.GetInt(src.Key)
		if v <= 0 {
			return ""
		}
		return strconv.Itoa(v)
	case "context_string":
		if src.Key == "" {
			return ""
		}
		return strings.TrimSpace(c.GetString(src.Key))
	case "request_header":
		if c == nil || c.Request == nil || src.Key == "" {
			return ""
		}
		return strings.TrimSpace(c.Request.Header.Get(src.Key))
	case "gjson":
		if src.Path == "" {
			return ""
		}
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return ""
		}
		values, err := common.ReadBodyJSONFields(storage, src.Path)
		if err != nil {
			return ""
		}
		res := values[0]
		if !res.Exists() {
			return ""
		}
		switch res.Type {
		case ojson.String, ojson.Number, ojson.True, ojson.False:
			return strings.TrimSpace(res.String())
		default:
			return strings.TrimSpace(res.Raw)
		}
	default:
		return ""
	}
}

func buildChannelAffinityCacheKeySuffix(rule operation_setting.ChannelAffinityRule, modelName string, usingGroup string, affinityValue string) string {
	parts := make([]string, 0, 4)
	if rule.IncludeRuleName && rule.Name != "" {
		parts = append(parts, rule.Name)
	}
	if rule.IncludeModelName && modelName != "" {
		parts = append(parts, modelName)
	}
	if rule.IncludeUsingGroup && usingGroup != "" {
		parts = append(parts, usingGroup)
	}
	parts = append(parts, affinityValue)
	return strings.Join(parts, ":")
}

func setChannelAffinityContext(c *gin.Context, meta channelAffinityMeta) {
	c.Set(ginKeyChannelAffinityCacheKey, meta.CacheKey)
	c.Set(ginKeyChannelAffinityTTLSeconds, meta.TTLSeconds)
	c.Set(ginKeyChannelAffinityMeta, meta)
}

// SetChannelAffinityRealGroup 更新 context 中记录的真实选中分组。
// 在非亲和命中路径（随机选渠道后）调用，确保 RecordChannelAffinity 能写入正确的 RealGroup。
func SetChannelAffinityRealGroup(c *gin.Context, realGroup string) {
	if c == nil || realGroup == "" {
		return
	}
	c.Set(ginKeyChannelAffinityRealGroup, realGroup)
}

func getChannelAffinityContext(c *gin.Context) (string, int, bool) {
	keyAny, ok := c.Get(ginKeyChannelAffinityCacheKey)
	if !ok {
		return "", 0, false
	}
	key, ok := keyAny.(string)
	if !ok || key == "" {
		return "", 0, false
	}
	ttlAny, ok := c.Get(ginKeyChannelAffinityTTLSeconds)
	if !ok {
		return key, 0, true
	}
	ttlSeconds, _ := ttlAny.(int)
	return key, ttlSeconds, true
}

func getChannelAffinityMeta(c *gin.Context) (channelAffinityMeta, bool) {
	anyMeta, ok := c.Get(ginKeyChannelAffinityMeta)
	if !ok {
		return channelAffinityMeta{}, false
	}
	meta, ok := anyMeta.(channelAffinityMeta)
	if !ok {
		return channelAffinityMeta{}, false
	}
	return meta, true
}

func GetChannelAffinityStatsContext(c *gin.Context) (ChannelAffinityStatsContext, bool) {
	if c == nil {
		return ChannelAffinityStatsContext{}, false
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return ChannelAffinityStatsContext{}, false
	}
	ruleName := strings.TrimSpace(meta.RuleName)
	keyFp := strings.TrimSpace(meta.KeyFingerprint)
	usingGroup := strings.TrimSpace(meta.UsingGroup)
	if ruleName == "" || keyFp == "" {
		return ChannelAffinityStatsContext{}, false
	}
	ttlSeconds := int64(meta.TTLSeconds)
	if ttlSeconds <= 0 {
		return ChannelAffinityStatsContext{}, false
	}
	return ChannelAffinityStatsContext{
		RuleName:       ruleName,
		UsingGroup:     usingGroup,
		KeyFingerprint: keyFp,
		TTLSeconds:     ttlSeconds,
	}, true
}

func affinityFingerprint(s string) string {
	if s == "" {
		return ""
	}
	hex := common.Sha1([]byte(s))
	if len(hex) >= 8 {
		return hex[:8]
	}
	return hex
}

func buildChannelAffinityKeyHint(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	if len(s) <= 12 {
		return s
	}
	return s[:4] + "..." + s[len(s)-4:]
}

func cloneStringAnyMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return map[string]any{}
	}
	dst := make(map[string]any, len(src))
	maps.Copy(dst, src)
	return dst
}

func mergeChannelOverride(base map[string]any, tpl map[string]any) map[string]any {
	if len(base) == 0 && len(tpl) == 0 {
		return map[string]any{}
	}
	if len(tpl) == 0 {
		return base
	}
	out := cloneStringAnyMap(base)
	for k, v := range tpl {
		if strings.EqualFold(strings.TrimSpace(k), "operations") {
			baseOps, hasBaseOps := extractParamOperations(out[k])
			tplOps, hasTplOps := extractParamOperations(v)
			if hasTplOps {
				if hasBaseOps {
					out[k] = append(tplOps, baseOps...)
				} else {
					out[k] = tplOps
				}
				continue
			}
		}
		if _, exists := out[k]; exists {
			continue
		}
		out[k] = v
	}
	return out
}

func extractParamOperations(value any) ([]any, bool) {
	switch ops := value.(type) {
	case []any:
		if len(ops) == 0 {
			return []any{}, true
		}
		cloned := make([]any, 0, len(ops))
		cloned = append(cloned, ops...)
		return cloned, true
	case []map[string]any:
		cloned := make([]any, 0, len(ops))
		for _, op := range ops {
			cloned = append(cloned, op)
		}
		return cloned, true
	default:
		return nil, false
	}
}

func appendChannelAffinityTemplateAdminInfo(c *gin.Context, meta channelAffinityMeta) {
	if c == nil {
		return
	}
	if len(meta.ParamTemplate) == 0 {
		return
	}

	templateInfo := map[string]any{
		"applied":             true,
		"rule_name":           meta.RuleName,
		"param_override_keys": len(meta.ParamTemplate),
	}
	if anyInfo, ok := c.Get(ginKeyChannelAffinityLogInfo); ok {
		if info, ok := anyInfo.(map[string]any); ok {
			info["override_template"] = templateInfo
			c.Set(ginKeyChannelAffinityLogInfo, info)
			return
		}
	}
	c.Set(ginKeyChannelAffinityLogInfo, map[string]any{
		"reason":            meta.RuleName,
		"rule_name":         meta.RuleName,
		"using_group":       meta.UsingGroup,
		"model":             meta.ModelName,
		"request_path":      meta.RequestPath,
		"key_source":        meta.KeySourceType,
		"key_key":           meta.KeySourceKey,
		"key_path":          meta.KeySourcePath,
		"key_hint":          meta.KeyHint,
		"key_fp":            meta.KeyFingerprint,
		"override_template": templateInfo,
	})
}

// ApplyChannelAffinityOverrideTemplate merges per-rule channel override templates onto the selected channel override config.
func ApplyChannelAffinityOverrideTemplate(c *gin.Context, paramOverride map[string]any) (map[string]any, bool) {
	if c == nil {
		return paramOverride, false
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return paramOverride, false
	}
	if len(meta.ParamTemplate) == 0 {
		return paramOverride, false
	}

	mergedParam := mergeChannelOverride(paramOverride, meta.ParamTemplate)
	appendChannelAffinityTemplateAdminInfo(c, meta)
	return mergedParam, true
}

func GetPreferredChannelByAffinity(c *gin.Context, modelName string, usingGroup string) (int, bool) {
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil || !setting.Enabled {
		return 0, false
	}
	state := RequestPolicy(c)
	path := ""
	if c != nil && c.Request != nil && c.Request.URL != nil {
		path = c.Request.URL.Path
	}
	userAgent := ""
	if c != nil && c.Request != nil {
		userAgent = c.Request.UserAgent()
	}

	for _, rule := range setting.Rules {
		if !matchAnyRegexCached(rule.ModelRegex, modelName) {
			continue
		}
		if len(rule.PathRegex) > 0 && !matchAnyRegexCached(rule.PathRegex, path) {
			continue
		}
		if len(rule.UserAgentInclude) > 0 && !matchAnyIncludeFold(rule.UserAgentInclude, userAgent) {
			continue
		}
		var affinityValue string
		var usedSource operation_setting.ChannelAffinityKeySource
		for _, src := range rule.KeySources {
			affinityValue = extractChannelAffinityValue(c, src)
			if affinityValue != "" {
				usedSource = src
				break
			}
		}
		if affinityValue == "" {
			continue
		}
		if rule.ValueRegex != "" && !matchAnyRegexCached([]string{rule.ValueRegex}, affinityValue) {
			continue
		}

		ttlSeconds := rule.TTLSeconds
		if ttlSeconds <= 0 {
			ttlSeconds = setting.DefaultTTLSeconds
		}
		cacheKeySuffix := buildChannelAffinityCacheKeySuffix(rule, modelName, usingGroup, affinityValue)
		cacheKeyFull := channelAffinityCacheNamespace + ":" + cacheKeySuffix
		state.SessionMode, state.SessionModeSource = EffectiveSessionMode(setting, rule)
		state.RuleName = rule.Name
		setChannelAffinityContext(c, channelAffinityMeta{
			CacheKey:         cacheKeyFull,
			TTLSeconds:       ttlSeconds,
			RuleName:         rule.Name,
			SkipRetry:        state.SessionMode == "strict",
			BreakUnavailable: rule.BreakAffinityOnUnavailable,
			BreakRateLimit:   rule.BreakAffinityOnRateLimit,
			IncludeModelName: rule.IncludeModelName,
			ParamTemplate:    cloneStringAnyMap(rule.ParamOverrideTemplate),
			KeySourceType:    strings.TrimSpace(usedSource.Type),
			KeySourceKey:     strings.TrimSpace(usedSource.Key),
			KeySourcePath:    strings.TrimSpace(usedSource.Path),
			KeyHint:          buildChannelAffinityKeyHint(affinityValue),
			KeyFingerprint:   affinityFingerprint(affinityValue),
			UsingGroup:       usingGroup,
			ModelName:        modelName,
			RequestPath:      path,
		})
		state.AddEvent(PolicyEvent{Decision: PolicyDecision{Action: "match", Reason: "session_rule_matched", Source: "session_rule"}})
		if state.SessionMode == "off" {
			return 0, false
		}

		cache := getChannelAffinityCache()
		binding, found, err := cache.Get(cacheKeySuffix)
		if err != nil {
			common.SysError(common.LogText("channel affinity cache get failed: key=%s, err=%v", cacheKeyFull, err))
			return 0, false
		}
		if found {
			// 把缓存中的真实分组写入 context，供后续迁移使用
			if binding.RealGroup != "" {
				c.Set(ginKeyChannelAffinityRealGroup, binding.RealGroup)
			}
			return binding.ChannelID, true
		}
		return 0, false
	}
	return 0, false
}

func ShouldSkipRetryAfterChannelAffinityFailure(c *gin.Context) bool {
	if c == nil {
		return false
	}
	v, ok := c.Get(ginKeyChannelAffinitySkipRetry)
	if ok {
		b, ok := v.(bool)
		if ok {
			return b
		}
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return false
	}
	return meta.SkipRetry
}

func ShouldBreakChannelAffinityOnUnavailable(c *gin.Context) bool {
	if c == nil {
		return false
	}
	v, ok := c.Get(ginKeyChannelAffinityBreakUnavailable)
	if ok {
		b, ok := v.(bool)
		if ok {
			return b
		}
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return false
	}
	return meta.BreakUnavailable
}

func ShouldBreakChannelAffinityOnRateLimit(c *gin.Context) bool {
	if c == nil {
		return false
	}
	v, ok := c.Get(ginKeyChannelAffinityBreakRateLimit)
	if ok {
		b, ok := v.(bool)
		if ok {
			return b
		}
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return false
	}
	return meta.BreakRateLimit
}

func ClearCurrentChannelAffinityCache(c *gin.Context) bool {
	if c == nil {
		return false
	}
	cacheKey, _, ok := getChannelAffinityContext(c)
	if !ok || cacheKey == "" {
		return false
	}

	cache := getChannelAffinityCache()
	deleted, err := cache.DeleteMany([]string{cacheKey})
	if err != nil {
		common.SysError(common.LogText("channel affinity cache delete current failed: err=%v", err))
		return false
	}
	c.Set(ginKeyChannelAffinitySkipRetry, false)
	for _, ok := range deleted {
		if ok {
			return true
		}
	}
	return false
}

func ShouldKeepChannelAffinityOnChannelDisabled() bool {
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil {
		return false
	}
	return setting.KeepOnChannelDisabled
}

func MarkChannelAffinityUsed(c *gin.Context, selectedGroup string, channelID int) {
	if c == nil || channelID <= 0 {
		return
	}
	meta, ok := getChannelAffinityMeta(c)
	if !ok {
		return
	}
	// 记录本次实际选中的真实分组，供 RecordChannelAffinity 和迁移逻辑使用
	if selectedGroup != "" {
		c.Set(ginKeyChannelAffinityRealGroup, selectedGroup)
	}
	if _, exists := c.Get(ginKeyChannelAffinityOriginalChannelID); !exists {
		c.Set(ginKeyChannelAffinityOriginalChannelID, channelID)
	}
	c.Set(ginKeyChannelAffinitySkipRetry, meta.SkipRetry)
	c.Set(ginKeyChannelAffinityBreakUnavailable, meta.BreakUnavailable)
	c.Set(ginKeyChannelAffinityBreakRateLimit, meta.BreakRateLimit)
	// Affinity consumes an attempt, but does not visit a normal priority tier.
	c.Set(ginKeyChannelAffinityRetryOffset, 1)
	info := map[string]any{
		"reason":                meta.RuleName,
		"rule_name":             meta.RuleName,
		"using_group":           meta.UsingGroup,
		"selected_group":        selectedGroup,
		"model":                 meta.ModelName,
		"request_path":          meta.RequestPath,
		"channel_id":            channelID,
		"key_source":            meta.KeySourceType,
		"key_key":               meta.KeySourceKey,
		"key_path":              meta.KeySourcePath,
		"key_hint":              meta.KeyHint,
		"key_fp":                meta.KeyFingerprint,
		"skip_retry_on_failure": meta.SkipRetry,
		"break_on_unavailable":  meta.BreakUnavailable,
		"break_on_rate_limit":   meta.BreakRateLimit,
	}
	c.Set(ginKeyChannelAffinityLogInfo, info)
}

func ShouldIgnoreCachedTokensAfterAffinitySwitch(c *gin.Context) bool {
	if c == nil || !operation_setting.IgnoreCachedTokensAfterAffinitySwitch() {
		return false
	}
	originalChannelID := c.GetInt(ginKeyChannelAffinityOriginalChannelID)
	if originalChannelID <= 0 {
		return false
	}
	currentChannelID := c.GetInt("channel_id")
	return currentChannelID > 0 && currentChannelID != originalChannelID
}

func AppendChannelAffinityAdminInfo(c *gin.Context, other *model.LogOther) {
	if c == nil || other == nil {
		return
	}
	anyInfo, ok := c.Get(ginKeyChannelAffinityLogInfo)
	if !ok || anyInfo == nil {
		return
	}
	// A short session key may be fully represented by key_hint; keep only its
	// fingerprint in durable logs.
	if info, ok := anyInfo.(map[string]any); ok {
		sanitized := cloneStringAnyMap(info)
		delete(sanitized, "key_hint")
		anyInfo = sanitized
	}
	other.SetAdmin("channel_affinity", anyInfo)
}

func RecordChannelAffinity(c *gin.Context, channelID int) {
	if channelID <= 0 {
		return
	}
	setting := operation_setting.GetChannelAffinitySetting()
	if RequestPolicy(c).SessionMode == "off" {
		return
	}
	if setting == nil || !setting.Enabled {
		return
	}

	// Guard: if affinity was bypassed due to model unavailability, don't overwrite
	// non-model-scoped affinity bindings.
	if c != nil && c.GetBool(ContextKeyBypassedAffinityForModel) {
		meta, ok := getChannelAffinityMeta(c)
		if !ok || !meta.IncludeModelName {
			logger.LogInfo(c, "channel affinity: skip write-back, bypassed due to model unavailability")
			return
		}
	}

	// Guard: if model fallback was used for this request, don't overwrite
	// non-model-scoped affinity bindings.
	if c != nil && c.GetBool(ContextKeyModelFallbackUsed) {
		meta, ok := getChannelAffinityMeta(c)
		if !ok || !meta.IncludeModelName {
			logger.LogInfo(c, "channel affinity: skip write-back, model fallback was used")
			return
		}
	}

	if setting.SwitchOnSuccess && c != nil {
		if successChannelID := c.GetInt("channel_id"); successChannelID > 0 {
			channelID = successChannelID
		}
	}
	cacheKey, ttlSeconds, ok := getChannelAffinityContext(c)
	if !ok {
		return
	}
	if ttlSeconds <= 0 {
		ttlSeconds = setting.DefaultTTLSeconds
	}
	if ttlSeconds <= 0 {
		ttlSeconds = 3600
	}

	// 从 context 读取本次请求实际选中的真实分组
	realGroup := ""
	if c != nil {
		if v, ok := c.Get(ginKeyChannelAffinityRealGroup); ok {
			realGroup, _ = v.(string)
		}
	}
	// 兜底：若 context 里没有真实分组（非 auto 场景），从 meta 读 UsingGroup
	if realGroup == "" {
		if meta, ok := getChannelAffinityMeta(c); ok {
			realGroup = meta.UsingGroup
		}
	}

	cache := getChannelAffinityCache()
	binding := ChannelAffinityBinding{ChannelID: channelID, RealGroup: realGroup}
	if err := cache.SetWithTTL(cacheKey, binding, time.Duration(ttlSeconds)*time.Second); err != nil {
		common.SysError(common.LogText("channel affinity cache set failed: key=%s, err=%v", cacheKey, err))
	}
	// 成功时清除失败状态，重置计数器
	stateCache := getChannelAffinityStateCache()
	if _, err := stateCache.DeleteMany([]string{cacheKey}); err != nil {
		common.SysError(fmt.Sprintf("channel affinity state cache reset failed: key=%s, err=%v", cacheKey, err))
	}
}

func RecordChannelAffinityFromContext(c *gin.Context) {
	channelID := c.GetInt("channel_id")
	RecordChannelAffinity(c, channelID)
}

func channelAffinityStateLock(cacheKey string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(cacheKey))
	idx := h.Sum32() % uint32(len(channelAffinityStateLocks))
	return &channelAffinityStateLocks[idx]
}

// getFirstAvailableChannelAcrossPriorities 从最高优先级开始逐层遍历，
// 排除 excludedChannelIDs，返回第一个可用渠道（跨优先级层寻找降级渠道）。
func getFirstAvailableChannelAcrossPriorities(group, modelName string, excludedChannelIDs map[int]struct{}) *model.Channel {
	ch, lastErr := GetFirstAvailableChannelAcrossPriorities(group, modelName, excludedChannelIDs)
	if lastErr != nil {
		common.SysLog(fmt.Sprintf("channel affinity: getFirstAvailableChannelAcrossPriorities group=%s model=%s err=%v", group, modelName, lastErr))
	}
	return ch
}

func getFirstAvailableChannelFromGroups(groups []string, modelName string, excludedChannelIDs map[int]struct{}) (*model.Channel, string) {
	seen := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		channel := getFirstAvailableChannelAcrossPriorities(group, modelName, excludedChannelIDs)
		if channel != nil && channel.Id > 0 {
			return channel, group
		}
	}
	return nil, ""
}

func channelAffinityFailureRecordSignature(record ChannelAffinityFailureRecord) string {
	return fmt.Sprintf("%d|%s|%d|%s|%s",
		record.FailedChannelID,
		strings.TrimSpace(record.Reason),
		record.StatusCode,
		record.ErrorCode,
		record.ErrorType,
	)
}

func upsertChannelAffinityFailureRecord(records []ChannelAffinityFailureRecord, record ChannelAffinityFailureRecord) []ChannelAffinityFailureRecord {
	if len(records) == 0 {
		return []ChannelAffinityFailureRecord{record}
	}

	signature := channelAffinityFailureRecordSignature(record)
	filtered := make([]ChannelAffinityFailureRecord, 0, len(records)+1)
	for _, existing := range records {
		if channelAffinityFailureRecordSignature(existing) == signature {
			continue
		}
		filtered = append(filtered, existing)
	}
	filtered = append(filtered, record)
	return filtered
}

func appendChannelAffinityFailureRecord(state *ChannelAffinityState, record ChannelAffinityFailureRecord) {
	if state == nil {
		return
	}
	state.FailureRecords = upsertChannelAffinityFailureRecord(state.FailureRecords, record)
}

func appendChannelAffinityFailureRecorder(cacheKey string, record ChannelAffinityFailureRecord) []ChannelAffinityFailureRecord {
	if cacheKey == "" {
		return nil
	}
	cache := getChannelAffinityFailureRecorderCache()
	recorder, _, err := cache.Get(cacheKey)
	if err != nil {
		common.SysError(fmt.Sprintf("channel affinity failure recorder cache get failed: key=%s, err=%v", cacheKey, err))
	}
	recorder.Records = upsertChannelAffinityFailureRecord(recorder.Records, record)
	recorder.UpdatedAtUnixSeconds = time.Now().Unix()
	if err := cache.SetWithTTL(cacheKey, recorder, channelAffinityFailureRecorderTTL); err != nil {
		common.SysError(fmt.Sprintf("channel affinity failure recorder cache set failed: key=%s, err=%v", cacheKey, err))
	}
	return recorder.Records
}

func channelAffinitySortedIDs(ids map[int]struct{}) []int {
	if len(ids) == 0 {
		return nil
	}
	result := make([]int, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	slices.Sort(result)
	return result
}

func buildChannelAffinityFailureRecord(
	c *gin.Context,
	oldBinding ChannelAffinityBinding,
	state ChannelAffinityState,
	extraExcluded map[int]struct{},
	reason ChannelAffinityFailureRecord,
	now int64,
) ChannelAffinityFailureRecord {
	record := reason
	record.RequestID = c.GetString(common.RequestIdKey)
	record.BoundChannelID = oldBinding.ChannelID
	record.FailCount = state.FailCount
	record.ExcludedChannelIDs = channelAffinitySortedIDs(extraExcluded)
	record.CreatedAtUnixSeconds = now
	if record.FailedChannelID == 0 {
		record.FailedChannelID = oldBinding.ChannelID
	}
	if meta, ok := getChannelAffinityMeta(c); ok {
		record.ModelName = meta.ModelName
		record.UsingGroup = meta.UsingGroup
		record.KeyFingerprint = meta.KeyFingerprint
	}
	if v, ok := c.Get(ginKeyChannelAffinityRealGroup); ok {
		if realGroup, _ := v.(string); realGroup != "" {
			record.RealGroup = realGroup
		}
	}
	if record.RealGroup == "" {
		record.RealGroup = oldBinding.RealGroup
	}
	return record
}

// HandleChannelAffinityFailure 处理渠道 5xx 失败：同一请求只记一次，累积到阈值且冷却期已过时迁移到新渠道
// extraExcluded 为本次请求已尝试过（失败过）的渠道集合，迁移时一并排除
func HandleChannelAffinityFailure(c *gin.Context, extraExcluded map[int]struct{}, reason ChannelAffinityFailureRecord) {
	cacheKey, ttlSeconds, ok := getChannelAffinityContext(c)
	if !ok || cacheKey == "" {
		return
	}
	setting := operation_setting.GetChannelAffinitySetting()
	if setting == nil || !setting.Enabled {
		return
	}

	mu := channelAffinityStateLock(cacheKey)
	mu.Lock()
	defer mu.Unlock()

	stateCache := getChannelAffinityStateCache()
	bindingCache := getChannelAffinityCache()

	state, _, _ := stateCache.Get(cacheKey)
	oldBinding, _, _ := bindingCache.Get(cacheKey)

	// 同一请求只贡献一次失败计数，防止单请求内多次重试污染跨请求计数
	currentRequestID := c.GetString(common.RequestIdKey)
	if currentRequestID != "" && state.LastRequestID == currentRequestID {
		logger.LogInfo(c, fmt.Sprintf("channel affinity: skip dup failure count, key=%s reqID=%s", cacheKey, currentRequestID))
		return
	}
	state.FailCount++
	state.LastRequestID = currentRequestID
	now := time.Now().Unix()
	failureRecord := buildChannelAffinityFailureRecord(c, oldBinding, state, extraExcluded, reason, now)
	appendChannelAffinityFailureRecord(&state, failureRecord)
	failureRecords := appendChannelAffinityFailureRecorder(cacheKey, failureRecord)
	logger.LogInfo(c, fmt.Sprintf("channel affinity: failure recorded key=%s failCount=%d threshold=%d boundChannel=%d",
		cacheKey, state.FailCount, channelAffinityFailThreshold, oldBinding.ChannelID))

	stateTTL := time.Duration(ttlSeconds) * time.Second

	// 未达到阈值，或者同一当前绑定仍在冷却期内，仅持久化计数。
	// 若绑定已从 A 迁移到 B，B 的连续失败不受 A 的冷却期限制。
	if state.FailCount < channelAffinityFailThreshold || (now < state.CooldownUntil && state.LastFailedChannelID == oldBinding.ChannelID) {
		if state.FailCount < channelAffinityFailThreshold {
			logger.LogInfo(c, fmt.Sprintf("channel affinity: below threshold (%d/%d), key=%s", state.FailCount, channelAffinityFailThreshold, cacheKey))
		} else {
			logger.LogInfo(c, fmt.Sprintf("channel affinity: in cooldown until=%d now=%d lastFailed=%d bound=%d, key=%s",
				state.CooldownUntil, now, state.LastFailedChannelID, oldBinding.ChannelID, cacheKey))
		}
		if err := stateCache.SetWithTTL(cacheKey, state, stateTTL); err != nil {
			common.SysError(fmt.Sprintf("channel affinity state cache set failed: key=%s, err=%v", cacheKey, err))
		}
		return
	}

	// 达到阈值且冷却期已过：构建排除集，合并旧亲和渠道和本次请求失败过的渠道
	excluded := make(map[int]struct{})
	if oldBinding.ChannelID > 0 {
		excluded[oldBinding.ChannelID] = struct{}{}
	}
	for id := range extraExcluded {
		excluded[id] = struct{}{}
	}
	logger.LogInfo(c, fmt.Sprintf("channel affinity: threshold reached, attempting migration key=%s excluded=%v", cacheKey, excluded))

	// 优先使用当前请求解析出的真实分组；binding 中的 RealGroup 可能因 auto-group 配置变化而过期。
	var candidateGroups []string
	if c != nil {
		if v, ok := c.Get(ginKeyChannelAffinityRealGroup); ok {
			if realGroup, _ := v.(string); realGroup != "" {
				candidateGroups = append(candidateGroups, realGroup)
			}
		}
	}
	modelName := ""
	if meta, ok := getChannelAffinityMeta(c); ok {
		modelName = meta.ModelName
		candidateGroups = append(candidateGroups, meta.UsingGroup)
	}
	candidateGroups = append(candidateGroups, oldBinding.RealGroup)

	// 遍历所有优先级寻找替代渠道
	newChannel, realGroup := getFirstAvailableChannelFromGroups(candidateGroups, modelName, excluded)
	if newChannel == nil || newChannel.Id <= 0 {
		// 找不到替代渠道，仅更新冷却期避免频繁触发
		logger.LogInfo(c, fmt.Sprintf("channel affinity: no alternative channel found, candidateGroups=%v model=%s excluded=%v key=%s",
			candidateGroups, modelName, excluded, cacheKey))
		state.CooldownUntil = now + int64(channelAffinityCooldownDuration.Seconds())
		state.LastFailedChannelID = oldBinding.ChannelID
		if err := stateCache.SetWithTTL(cacheKey, state, stateTTL); err != nil {
			common.SysError(fmt.Sprintf("channel affinity state cache set failed: key=%s, err=%v", cacheKey, err))
		}
		return
	}

	// 写入新渠道绑定（RealGroup 沿用当前真实分组）
	newBinding := ChannelAffinityBinding{ChannelID: newChannel.Id, RealGroup: realGroup}
	if err := bindingCache.SetWithTTL(cacheKey, newBinding, time.Duration(ttlSeconds)*time.Second); err != nil {
		common.SysError(fmt.Sprintf("channel affinity binding cache migrate failed: key=%s, err=%v", cacheKey, err))
		return
	}

	// 重置状态并写入冷却期
	newState := ChannelAffinityState{
		FailCount:           0,
		LastFailedChannelID: oldBinding.ChannelID,
		CooldownUntil:       now + int64(channelAffinityCooldownDuration.Seconds()),
		LastSwitchAt:        now,
	}
	if err := stateCache.SetWithTTL(cacheKey, newState, stateTTL); err != nil {
		common.SysError(fmt.Sprintf("channel affinity state cache set failed: key=%s, err=%v", cacheKey, err))
	}
	common.SysLog(fmt.Sprintf("channel affinity migrated: key=%s old=%d new=%d group=%s reason=%s failCount=%d threshold=%d records=%s",
		cacheKey, oldBinding.ChannelID, newChannel.Id, realGroup, reason.Reason, state.FailCount, channelAffinityFailThreshold, common.GetJsonString(failureRecords)))
}

// InvalidateChannelAffinity 清除当前请求的渠道亲和性缓存，使下次请求重新选渠道
func InvalidateChannelAffinity(c *gin.Context) {
	cacheKey, _, ok := getChannelAffinityContext(c)
	if !ok || cacheKey == "" {
		return
	}
	affinityCache := getChannelAffinityCache()
	if _, err := affinityCache.DeleteMany([]string{cacheKey}); err != nil {
		common.SysError(fmt.Sprintf("channel affinity cache invalidate failed: key=%s, err=%v", cacheKey, err))
	}
}

type ChannelAffinityUsageCacheStats struct {
	RuleName            string `json:"rule_name"`
	UsingGroup          string `json:"using_group"`
	KeyFingerprint      string `json:"key_fp"`
	CachedTokenRateMode string `json:"cached_token_rate_mode"`

	Hit           int64 `json:"hit"`
	Total         int64 `json:"total"`
	WindowSeconds int64 `json:"window_seconds"`

	PromptTokens         int64 `json:"prompt_tokens"`
	CompletionTokens     int64 `json:"completion_tokens"`
	TotalTokens          int64 `json:"total_tokens"`
	CachedTokens         int64 `json:"cached_tokens"`
	PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens"`
	LastSeenAt           int64 `json:"last_seen_at"`
}

type ChannelAffinityUsageCacheCounters struct {
	CachedTokenRateMode string `json:"cached_token_rate_mode"`

	Hit           int64 `json:"hit"`
	Total         int64 `json:"total"`
	WindowSeconds int64 `json:"window_seconds"`

	PromptTokens         int64 `json:"prompt_tokens"`
	CompletionTokens     int64 `json:"completion_tokens"`
	TotalTokens          int64 `json:"total_tokens"`
	CachedTokens         int64 `json:"cached_tokens"`
	PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens"`
	LastSeenAt           int64 `json:"last_seen_at"`
}

var channelAffinityUsageCacheStatsLocks [64]sync.Mutex

// ObserveChannelAffinityUsageCacheByRelayFormat records usage cache stats with a stable rate mode derived from relay format.
func ObserveChannelAffinityUsageCacheByRelayFormat(c *gin.Context, usage *dto.Usage, relayFormat types.RelayFormat) {
	ObserveChannelAffinityUsageCacheFromContext(c, usage, cachedTokenRateModeByRelayFormat(relayFormat))
}

func ObserveChannelAffinityUsageCacheFromContext(c *gin.Context, usage *dto.Usage, cachedTokenRateMode string) {
	statsCtx, ok := GetChannelAffinityStatsContext(c)
	if !ok {
		return
	}
	observeChannelAffinityUsageCache(statsCtx, usage, cachedTokenRateMode)
}

func GetChannelAffinityUsageCacheStats(ruleName, usingGroup, keyFp string) ChannelAffinityUsageCacheStats {
	ruleName = strings.TrimSpace(ruleName)
	usingGroup = strings.TrimSpace(usingGroup)
	keyFp = strings.TrimSpace(keyFp)

	entryKey := channelAffinityUsageCacheEntryKey(ruleName, usingGroup, keyFp)
	if entryKey == "" {
		return ChannelAffinityUsageCacheStats{
			RuleName:       ruleName,
			UsingGroup:     usingGroup,
			KeyFingerprint: keyFp,
		}
	}

	cache := getChannelAffinityUsageCacheStatsCache()
	v, found, err := cache.Get(entryKey)
	if err != nil || !found {
		return ChannelAffinityUsageCacheStats{
			RuleName:       ruleName,
			UsingGroup:     usingGroup,
			KeyFingerprint: keyFp,
		}
	}
	return ChannelAffinityUsageCacheStats{
		CachedTokenRateMode:  v.CachedTokenRateMode,
		RuleName:             ruleName,
		UsingGroup:           usingGroup,
		KeyFingerprint:       keyFp,
		Hit:                  v.Hit,
		Total:                v.Total,
		WindowSeconds:        v.WindowSeconds,
		PromptTokens:         v.PromptTokens,
		CompletionTokens:     v.CompletionTokens,
		TotalTokens:          v.TotalTokens,
		CachedTokens:         v.CachedTokens,
		PromptCacheHitTokens: v.PromptCacheHitTokens,
		LastSeenAt:           v.LastSeenAt,
	}
}

func observeChannelAffinityUsageCache(statsCtx ChannelAffinityStatsContext, usage *dto.Usage, cachedTokenRateMode string) {
	entryKey := channelAffinityUsageCacheEntryKey(statsCtx.RuleName, statsCtx.UsingGroup, statsCtx.KeyFingerprint)
	if entryKey == "" {
		return
	}

	windowSeconds := statsCtx.TTLSeconds
	if windowSeconds <= 0 {
		return
	}

	cache := getChannelAffinityUsageCacheStatsCache()
	ttl := time.Duration(windowSeconds) * time.Second

	lock := channelAffinityUsageCacheStatsLock(entryKey)
	lock.Lock()
	defer lock.Unlock()

	prev, found, err := cache.Get(entryKey)
	if err != nil {
		return
	}
	next := prev
	if !found {
		next = ChannelAffinityUsageCacheCounters{}
	}
	currentMode := normalizeCachedTokenRateMode(cachedTokenRateMode)
	if currentMode != "" {
		if next.CachedTokenRateMode == "" {
			next.CachedTokenRateMode = currentMode
		} else if next.CachedTokenRateMode != currentMode && next.CachedTokenRateMode != cacheTokenRateModeMixed {
			next.CachedTokenRateMode = cacheTokenRateModeMixed
		}
	}
	next.Total++
	hit, cachedTokens, promptCacheHitTokens := usageCacheSignals(usage)
	if hit {
		next.Hit++
	}
	next.WindowSeconds = windowSeconds
	next.LastSeenAt = time.Now().Unix()
	next.CachedTokens += cachedTokens
	next.PromptCacheHitTokens += promptCacheHitTokens
	next.PromptTokens += int64(usagePromptTokens(usage))
	next.CompletionTokens += int64(usageCompletionTokens(usage))
	next.TotalTokens += int64(usageTotalTokens(usage))
	_ = cache.SetWithTTL(entryKey, next, ttl)
}

func normalizeCachedTokenRateMode(mode string) string {
	switch mode {
	case cacheTokenRateModeCachedOverPrompt:
		return cacheTokenRateModeCachedOverPrompt
	case cacheTokenRateModeCachedOverPromptPlusCached:
		return cacheTokenRateModeCachedOverPromptPlusCached
	case cacheTokenRateModeMixed:
		return cacheTokenRateModeMixed
	default:
		return ""
	}
}

func cachedTokenRateModeByRelayFormat(relayFormat types.RelayFormat) string {
	switch relayFormat {
	case types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		return cacheTokenRateModeCachedOverPrompt
	case types.RelayFormatClaude:
		return cacheTokenRateModeCachedOverPromptPlusCached
	default:
		return ""
	}
}

func channelAffinityUsageCacheEntryKey(ruleName, usingGroup, keyFp string) string {
	ruleName = strings.TrimSpace(ruleName)
	usingGroup = strings.TrimSpace(usingGroup)
	keyFp = strings.TrimSpace(keyFp)
	if ruleName == "" || keyFp == "" {
		return ""
	}
	return ruleName + "\n" + usingGroup + "\n" + keyFp
}

func usageCacheSignals(usage *dto.Usage) (hit bool, cachedTokens int64, promptCacheHitTokens int64) {
	if usage == nil {
		return false, 0, 0
	}

	cached := int64(0)
	if usage.PromptTokensDetails.CachedTokens > 0 {
		cached = int64(usage.PromptTokensDetails.CachedTokens)
	} else if usage.InputTokensDetails != nil && usage.InputTokensDetails.CachedTokens > 0 {
		cached = int64(usage.InputTokensDetails.CachedTokens)
	}
	pcht := int64(0)
	if usage.PromptCacheHitTokens > 0 {
		pcht = int64(usage.PromptCacheHitTokens)
	}
	return cached > 0 || pcht > 0, cached, pcht
}

func usagePromptTokens(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	if usage.PromptTokens > 0 {
		return usage.PromptTokens
	}
	return usage.InputTokens
}

func usageCompletionTokens(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	if usage.CompletionTokens > 0 {
		return usage.CompletionTokens
	}
	return usage.OutputTokens
}

func usageTotalTokens(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	if usage.TotalTokens > 0 {
		return usage.TotalTokens
	}
	pt := usagePromptTokens(usage)
	ct := usageCompletionTokens(usage)
	if pt > 0 || ct > 0 {
		return pt + ct
	}
	return 0
}

func getChannelAffinityUsageCacheStatsCache() *cachex.HybridCache[ChannelAffinityUsageCacheCounters] {
	channelAffinityUsageCacheStatsOnce.Do(func() {
		setting := operation_setting.GetChannelAffinitySetting()
		capacity := 100_000
		defaultTTLSeconds := 3600
		if setting != nil {
			if setting.MaxEntries > 0 {
				capacity = setting.MaxEntries
			}
			if setting.DefaultTTLSeconds > 0 {
				defaultTTLSeconds = setting.DefaultTTLSeconds
			}
		}

		channelAffinityUsageCacheStatsCache = cachex.NewHybridCache[ChannelAffinityUsageCacheCounters](cachex.HybridCacheConfig[ChannelAffinityUsageCacheCounters]{
			Namespace: cachex.Namespace(channelAffinityUsageCacheStatsNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[ChannelAffinityUsageCacheCounters]{},
			Memory: func() *hot.HotCache[string, ChannelAffinityUsageCacheCounters] {
				return hot.NewHotCache[string, ChannelAffinityUsageCacheCounters](hot.LRU, capacity).
					WithTTL(time.Duration(defaultTTLSeconds) * time.Second).
					WithJanitor().
					Build()
			},
		})
	})
	return channelAffinityUsageCacheStatsCache
}

func channelAffinityUsageCacheStatsLock(key string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	idx := h.Sum32() % uint32(len(channelAffinityUsageCacheStatsLocks))
	return &channelAffinityUsageCacheStatsLocks[idx]
}
