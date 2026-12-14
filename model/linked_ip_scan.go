package model

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"

	"github.com/QuantumNous/new-api/common"
)

var (
	ErrIPScanChanged  = common.NewMessage("Detection results changed. Preview again before continuing.")
	ErrIPScanDisabled = common.NewMessage("Enable IP blocking and linked account disabling before running detection.")
)

type LinkedIPScanResult struct {
	LinkedDisableResult
	WindowHours    int64  `json:"window_hours"`
	UserLimit      int    `json:"user_limit"`
	LinkedEnabled  bool   `json:"linked_enabled"`
	NewIPCount     int    `json:"new_ip_count"`
	BlockedIPCount int    `json:"blocked_ip_count"`
	PreviewID      string `json:"preview_id,omitempty"`
}

type linkedIPPlan struct {
	targets map[int]string
	apply   bool
}

func PreviewLinkedIPScan(ctx context.Context) (LinkedIPScanResult, error) {
	result, _, _, err := prepareLinkedIPScan(ctx)
	return result, err
}

func prepareLinkedIPScan(ctx context.Context) (LinkedIPScanResult, *loginIPScan, *linkedIPPlan, error) {
	revision := linkedIPRevision.Load()
	policy := currentLoginIPPolicy()
	result := LinkedIPScanResult{WindowHours: policy.window / 3600, UserLimit: policy.limit, LinkedEnabled: linkedDisableEnabled()}
	blocks := currentIPBlocks()
	all := make(map[string]struct{}, len(blocks.manual)+len(blocks.automatic))
	for addr := range blocks.manual {
		all[addr.String()] = struct{}{}
	}
	if !result.LinkedEnabled || policy.limit == 0 {
		for ip := range blocks.automatic {
			all[ip] = struct{}{}
		}
		result.BlockedIPCount = len(all)
		return result, nil, nil, nil
	}
	scan, err := scanLoginIPs(ctx, policy, common.GetTimestamp())
	if err != nil {
		return result, nil, nil, err
	}
	// An existing manual block is already effective. Do not silently
	// add a second, automatic restriction to the same address.
	scan.added = slices.DeleteFunc(scan.added, func(block LoginIPBlock) bool {
		_, manual := all[block.IP]
		if manual {
			delete(scan.blocks, block.IP)
		}
		return manual
	})
	blocks.automatic = scan.blocks
	for ip := range scan.blocks {
		all[ip] = struct{}{}
	}
	result.NewIPCount = len(scan.added)
	result.BlockedIPCount = len(all)
	plan := &linkedIPPlan{targets: make(map[int]string)}
	result.LinkedDisableResult, err = runLinkedIPPass(ctx, "", blocks, revision, plan)
	if err != nil {
		return result, nil, nil, err
	}

	// The browser receives only a fingerprint. Never accept client-supplied
	// addresses or account IDs, even if their counts match the preview.
	digest := sha256.New()
	for _, ip := range slices.Sorted(maps.Keys(all)) {
		fmt.Fprintln(digest, ip)
	}
	for _, id := range slices.Sorted(maps.Keys(plan.targets)) {
		fmt.Fprintln(digest, id, plan.targets[id])
	}
	result.PreviewID = fmt.Sprintf("%x", digest.Sum(nil))
	return result, scan, plan, nil
}

// The task may have waited for a worker. Rebuild and verify the preview
// before mutating the block list, then use the normal account protections.
func ExecuteLinkedIPScan(ctx context.Context, taskID string, confirmed LinkedIPScanResult) (LinkedIPScanResult, error) {
	revision := linkedIPRevision.Load()
	result, scan, plan, err := prepareLinkedIPScan(ctx)
	if err != nil {
		return LinkedIPScanResult{}, err
	}
	if scan == nil {
		return LinkedIPScanResult{}, ErrIPScanDisabled
	}
	if confirmed != result {
		return LinkedIPScanResult{}, ErrIPScanChanged
	}
	result.LinkedDisableResult = LinkedDisableResult{}
	result.NewIPCount = 0
	result.PreviewID = ""
	if err := ctx.Err(); err != nil {
		return result, err
	}
	loginIPs.Lock()
	if revision != linkedIPRevision.Load() || !linkedDisableEnabled() || currentLoginIPPolicy() != loginIPs.policy {
		loginIPs.Unlock()
		return result, ErrIPScanChanged
	}
	if len(scan.added) > 0 {
		if err := saveIPBlocks(scan.added); err != nil {
			loginIPs.Unlock()
			return result, err
		}
		// Keep successful logins that arrived while the preview was running.
		for _, b := range scan.added {
			delete(loginIPs.recent, b.IP)
		}
		loginIPs.blocked.Store(&scan.blocks)
		revision = linkedIPRevision.Add(1)
	}
	loginIPs.Unlock()
	result.NewIPCount = confirmed.NewIPCount
	plan.apply = true
	result.LinkedDisableResult, err = runLinkedIPPass(ctx, taskID, currentIPBlocks(), revision, plan)
	return result, err
}
