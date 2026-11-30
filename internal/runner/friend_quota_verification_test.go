package runner

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SilkageNet/mygardenworld/internal/automation"
	"github.com/SilkageNet/mygardenworld/internal/babigame/clientproto"
)

func TestFriendQuotaVerificationMissingStateDefersOnlyThatRPC(t *testing.T) {
	now := time.Date(2026, 11, 30, 7, 0, 0, 0, time.UTC)
	rpc := clientproto.RPCFrdStealEnterFrdSteal.String()
	op := &automation.PlannedOp{Kind: rpc, OperationID: "ordinary", Lane: automation.LaneSide, Category: "plant", Action: "sync"}
	elf := *op
	elf.OperationID, elf.FeatureID = "elves", "plant.friend_steal_elves"
	visit := &automation.PlannedOp{Kind: clientproto.RPCFrdHomeGetFrdHomeInfo.String(), Lane: automation.LaneSide}
	for _, tc := range []struct {
		name, raw, ns, record, entries, reset string
	}{
		{"empty ACK", `{}`, "missing", "missing", "missing", "missing"},
		{"explicit empty map without day", `{"111":{"0":{"1":{}}}}`, "object(1)", "object(1)", "object(0)", "missing"},
		{"stale reset", fmt.Sprintf(`{"111":{"0":{"0":987654321,"1":{"987654321":2},"3":%d}}}`, now.Add(-24*time.Hour).UnixMilli()), "object(1)", "object(3)", "object(1)", "number"},
		{"unreadable date", `{"111":{"0":{"1":null,"3":"sensitive-value"}},"7":{"secret":"sensitive-value"}}`, "object(1)", "object(2)", "null", "string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newOperationEventTestRunner()
			r.bus = NewBus()
			r.state.ApplyV([]byte(fmt.Sprintf(`{"24":{"0":{"0":100,"9":%d},"1":[]}}`, now.UnixMilli())))
			r.state.ApplyV([]byte(tc.raw))
			for i, delay := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute} {
				at := now.Add(time.Duration(i) * 10 * time.Minute)
				r.handleOperationSuccess(t.Context(), operationResult{
					operationAttempt: operationAttempt{op: op, args: "sensitive-value"}, finishedAt: at, raw: []byte(tc.raw),
				})
				for _, variant := range []*automation.PlannedOp{op, &elf} {
					cd, ok := r.operationCoolingDown(variant, at)
					if !ok || cd.Until.Sub(at) != delay {
						t.Fatalf("cooldown = %+v, want %v", cd, delay)
					}
				}
				if _, ok := r.operationCoolingDown(visit, at); ok {
					t.Fatal("quota verification deferred a garden visit")
				}
				event := r.bus.recentEvents[len(r.bus.recentEvents)-1]
				if event.Kind != "operation_deferred" || !strings.Contains(event.Message, "今日摸花次数仍未同步") {
					t.Fatalf("unexpected event: %+v", event)
				}
				var fields map[string]any
				if err := json.Unmarshal([]byte(event.PayloadJSON), &fields); err != nil {
					t.Fatal(err)
				}
				ack, _ := fields["verificationReply"].(map[string]any)
				if ack["111"] != tc.ns || ack["111.0"] != tc.record ||
					ack["111.0.1"] != tc.entries || ack["111.0.3"] != tc.reset || fields["purchaseResetDate"] != "2026-11-30" ||
					strings.Contains(event.PayloadJSON, "sensitive-value") || strings.Contains(event.PayloadJSON, "987654321") {
					t.Fatalf("unexpected evidence: %s", event.PayloadJSON)
				}
			}
			fresh := []byte(fmt.Sprintf(`{"111":{"0":{"1":{},"3":%d}}}`, now.UnixMilli()))
			r.state.ApplyV(fresh)
			r.handleOperationSuccess(t.Context(), operationResult{operationAttempt: operationAttempt{op: op}, raw: fresh, finishedAt: now.Add(time.Hour)})
			if _, exists := r.operationCooldowns[operationCooldownKey(op)]; exists ||
				r.bus.recentEvents[len(r.bus.recentEvents)-1].Kind != "operation_ack" {
				t.Fatal("fresh, authoritative empty map should complete verification")
			}
		})
	}
}

func TestFriendQuotaRecordsLatestStartupEvidence(t *testing.T) {
	r := newOperationEventTestRunner()
	login, lazy := clientproto.RPCIndexLogin.String(), clientproto.RPCUsrLazySync.String()
	r.observeStartupFriendQuota(login, []byte(`{"111":{"0":{"1":{"987654321":5},"2":{},"3":"1795996800000"}}}`))
	r.observeStartupFriendQuota(lazy, []byte(`{"111":{"2":{}}}`))
	if got := r.startupFriendQuota; got.Source != login || got.UsedMap != "object(1)" || got.DateMap != "object(0)" || got.ResetDay != "2026-11-30" {
		t.Fatalf("lost login evidence: %+v", got)
	}
	r.observeStartupFriendQuota(lazy, []byte(`{"111":{"0":{"1":{},"2":{"987654321":"private"}}}}`))
	if got := r.startupFriendQuota; got.Source != lazy || got.UsedMap != "object(0)" || got.DateMap != "object(1)" || got.Reset != "missing" {
		t.Fatalf("lost lazy-sync evidence: %+v", got)
	}
	r.observeStartupFriendQuota(login, []byte(`{}`))
	if got := r.startupFriendQuota; got.Source != login || got.Record != "missing" || got.ResetDay != "" {
		t.Fatalf("stale previous session evidence: %+v", got)
	}
}
