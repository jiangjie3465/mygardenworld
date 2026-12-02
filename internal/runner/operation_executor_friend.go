package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/SilkageNet/mygardenworld/internal/automation"
	"github.com/SilkageNet/mygardenworld/internal/babigame/clientproto"
	"github.com/SilkageNet/mygardenworld/internal/state"
)

// A successful verification can acknowledge the request without supplying the
// current day's counters. Back off only the verification RPC. A later state
// update can make the next garden visit or pick runnable immediately.
func (r *Runner) deferFriendQuotaVerification(result operationResult, view state.FriendTouchView) {
	op := result.op
	reason := "服务端已应答，今日摸花次数仍未同步"
	fields := map[string]any{
		"rpc": op.Kind, "usedObserved": view.StealObserved, "usedResetDate": friendQuotaDate(view.StealRTimeMs),
		"purchasesObserved": view.StealCntBuyObserved, "purchaseResetDate": friendQuotaDate(view.StealCntBuyRTimeMs),
	}
	if op.Kind == clientproto.RPCFrdEnter.String() {
		reason = "好友关系已应答，跨日购买的摸花次数仍未确认"
	} else {
		r.mu.RLock()
		fields["startupReply"] = r.startupFriendQuota
		r.mu.RUnlock()
		fields["verificationReply"] = summarizeFriendQuota(result.raw)
	}
	cd := r.setSideOperationCooldown(op, result.finishedAt, nil, reason, 0)
	fields["cooldownUntilMs"] = cd.Until.UnixMilli()
	evidence, _ := json.Marshal(fields)
	r.emit(Event{
		Kind: "operation_deferred", Category: op.Category, Domain: op.Domain, Action: "blocked",
		Label: operationEventLabel(op), Level: "warn", PayloadJSON: string(evidence),
		Message: fmt.Sprintf("%s，%d 分钟后重试。期间收到今日次数即可继续。", reason, int(cd.Until.Sub(result.finishedAt)/time.Minute)),
	})
}

type friendQuotaShape struct {
	Source   string `json:"source,omitempty"`
	NS       string `json:"111"`
	Record   string `json:"111.0"`
	UsedMap  string `json:"111.0.1"`
	DateMap  string `json:"111.0.2"`
	Reset    string `json:"111.0.3"`
	ResetDay string `json:"resetDay,omitempty"`
}

// Only retain structure from the counter namespace. The surrounding payload
// can contain credentials, profiles and friend UIDs.
func summarizeFriendQuota(raw json.RawMessage) friendQuotaShape {
	var envelope struct {
		Namespace json.RawMessage `json:"111"`
	}
	_ = json.Unmarshal(raw, &envelope)
	var ns any
	reply := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(envelope.Namespace))
	decoder.UseNumber()
	if decoder.Decode(&ns) == nil {
		reply["111"] = ns
	}
	nsFields, _ := ns.(map[string]any)
	counters, _ := nsFields["0"].(map[string]any)
	var reset json.Number
	switch v := counters["3"].(type) {
	case json.Number:
		reset = v
	case string:
		reset = json.Number(v)
	}
	ms, _ := reset.Int64()
	return friendQuotaShape{
		NS: quotaFieldShape(reply, "111"), Record: quotaFieldShape(nsFields, "0"),
		UsedMap: quotaFieldShape(counters, "1"), DateMap: quotaFieldShape(counters, "2"),
		Reset: quotaFieldShape(counters, "3"), ResetDay: friendQuotaDate(ms),
	}
}

func (r *Runner) observeStartupFriendQuota(source string, raw json.RawMessage) {
	shape := summarizeFriendQuota(raw)
	shape.Source = source
	r.mu.Lock()
	defer r.mu.Unlock()
	// An empty lazy sync must not erase a counter record delivered at login.
	// A new login, even an empty one, begins a new observation window.
	if source != clientproto.RPCUsrLazySync.String() || shape.Record != "missing" || r.startupFriendQuota.Record == "missing" || r.startupFriendQuota.Source == "" {
		r.startupFriendQuota = shape
	}
}

func quotaFieldShape(fields map[string]any, key string) string {
	value, ok := fields[key]
	if !ok {
		return "missing"
	}
	switch v := value.(type) {
	case map[string]any:
		return fmt.Sprintf("object(%d)", len(v))
	case []any:
		return fmt.Sprintf("array(%d)", len(v))
	case nil:
		return "null"
	case string:
		return "string"
	case json.Number:
		return "number"
	default:
		return "boolean"
	}
}

func friendQuotaDate(ms int64) string {
	if ms <= 0 {
		return ""
	}
	date := time.UnixMilli(ms).In(time.FixedZone("Asia/Shanghai", 8*60*60))
	if date.Year() < 1970 || date.Year() > 2100 {
		return "out_of_range"
	}
	return date.Format(time.DateOnly)
}

func friendTouchOtherInfoRequest(op *automation.PlannedOp) (clientproto.FrdExtGetFrdOtherInfoByUidsRequest, error) {
	if err := validateFriendTouchSyncOperation(op, true); err != nil {
		return clientproto.FrdExtGetFrdOtherInfoByUidsRequest{}, err
	}
	return clientproto.FrdExtGetFrdOtherInfoByUidsRequest{
		UIDs:  append(clientproto.RPCUIDList(nil), op.TargetUIDs...),
		Steal: 1,
	}, nil
}

func friendTouchBuyRequest(op *automation.PlannedOp) (clientproto.FrdExtBuyStealCntRequest, error) {
	if op == nil || op.TargetUID <= 0 || op.Count != 1 {
		return clientproto.FrdExtBuyStealCntRequest{}, fmt.Errorf("frdExt.buyStealCnt requires frdUid and buyCnt=1")
	}
	// The intended land and flower bind the send-time check to the priced
	// opportunity. The game only receives the friend and purchase count.
	if op.TargetID < 0 || op.FlowerID < 0 || (op.TargetID == 0) != (op.FlowerID == 0) ||
		len(op.TargetUIDs) != 0 || op.ItemID != 0 ||
		len(op.LandIDs) != 0 || len(op.SlotIDs) != 0 || len(op.FlowerIDs) != 0 ||
		plannedOpHasCyclicNoteTargets(op) {
		return clientproto.FrdExtBuyStealCntRequest{}, fmt.Errorf("frdExt.buyStealCnt carries unexpected fields")
	}
	if op.GoldCost != 0 || op.DiamondCost != 0 || len(op.ItemCost) != 1 {
		return clientproto.FrdExtBuyStealCntRequest{}, fmt.Errorf("frdExt.buyStealCnt requires ItemCost only")
	}
	return clientproto.FrdExtBuyStealCntRequest{FrdUid: op.TargetUID, BuyCnt: op.Count}, nil
}

func friendTouchVerificationArgs(op *automation.PlannedOp) (any, error) {
	if err := validateFriendTouchVerificationOperation(op); err != nil {
		return nil, err
	}
	// Do not put the account-bound fingerprint into operation logs.
	return map[string]any{"point": []any{int32(rqstPointFriendSteal), "<device-fingerprint>"}}, nil
}

func validateFriendTouchVerificationOperation(op *automation.PlannedOp) error {
	if op == nil {
		return fmt.Errorf("frdSteal.enterFrdSteal verification operation is nil")
	}
	if op.Count != 0 || op.TargetID != 0 || op.TargetUID != 0 || op.ItemID != 0 || op.FlowerID != 0 || op.VaseID != 0 ||
		len(op.TargetUIDs) != 0 || len(op.LandIDs) != 0 || len(op.SlotIDs) != 0 || len(op.FlowerIDs) != 0 ||
		plannedOpHasCyclicNoteTargets(op) || op.GoldCost != 0 || op.DiamondCost != 0 || len(op.ItemCost) != 0 {
		return fmt.Errorf("frdSteal.enterFrdSteal verification carries unexpected fields")
	}
	return nil
}

func runFriendTouchVerification(ctx context.Context, rt operationRuntime, op *automation.PlannedOp) (json.RawMessage, error) {
	if err := validateFriendTouchVerificationOperation(op); err != nil {
		return nil, err
	}
	if rt.runner == nil {
		return nil, fmt.Errorf("frdSteal.enterFrdSteal runner unavailable")
	}
	rt.runner.mu.RLock()
	session := rt.runner.session
	rt.runner.mu.RUnlock()
	if session == nil {
		return nil, fmt.Errorf("frdSteal.enterFrdSteal session unavailable")
	}
	req := clientproto.FrdStealEnterFrdStealRequest{
		"point": []any{int32(rqstPointFriendSteal), buildDeviceFingerprint(session.DeviceID)},
	}
	raw, err := checkedStateDelta(rt.rpc.FrdSteal().EnterFrdSteal(ctx, req))
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func friendTouchGardenRequest(op *automation.PlannedOp) (clientproto.FrdHomeGetFrdHomeInfoRequest, error) {
	if op == nil || op.TargetUID <= 0 {
		return clientproto.FrdHomeGetFrdHomeInfoRequest{}, fmt.Errorf("frdHome.getFrdHomeInfo requires frdUid")
	}
	if op.Count != 0 || op.TargetID != 0 || op.ItemID != 0 || op.FlowerID != 0 || op.VaseID != 0 ||
		len(op.TargetUIDs) != 0 || len(op.LandIDs) != 0 || len(op.SlotIDs) != 0 || len(op.FlowerIDs) != 0 ||
		plannedOpHasCyclicNoteTargets(op) || op.GoldCost != 0 || op.DiamondCost != 0 || len(op.ItemCost) != 0 {
		return clientproto.FrdHomeGetFrdHomeInfoRequest{}, fmt.Errorf("frdHome.getFrdHomeInfo carries unexpected fields")
	}
	return clientproto.FrdHomeGetFrdHomeInfoRequest{FrdUid: op.TargetUID}, nil
}

func friendTouchStealRequest(op *automation.PlannedOp) (clientproto.FrdStealStealRequest, error) {
	if op == nil || op.TargetUID <= 0 || op.TargetID <= 0 || op.Count != 1 {
		return clientproto.FrdStealStealRequest{}, fmt.Errorf("frdSteal.steal requires frdUid, landId and count=1")
	}
	itemIDUnexpected := op.ItemID != 0 && op.Action != "steal_elves"
	flowerIDUnexpected := op.FlowerID != 0 && op.Action != "steal"
	if len(op.TargetUIDs) != 0 || itemIDUnexpected || flowerIDUnexpected || op.VaseID != 0 || op.SlotID != 0 ||
		len(op.LandIDs) != 0 || len(op.SlotIDs) != 0 || len(op.FlowerIDs) != 0 ||
		plannedOpHasCyclicNoteTargets(op) || op.GoldCost != 0 || op.DiamondCost != 0 || len(op.ItemCost) != 0 {
		return clientproto.FrdStealStealRequest{}, fmt.Errorf("frdSteal.steal carries unexpected fields")
	}
	return clientproto.FrdStealStealRequest{
		FrdUid:     op.TargetUID,
		LandId:     op.TargetID,
		StealElves: stealElvesFlag(op),
	}, nil
}

func stealElvesFlag(op *automation.PlannedOp) clientproto.RPCInt {
	if op != nil && op.Action == "steal_elves" {
		return 1
	}
	return 0
}

func validateFriendTouchSyncOperation(op *automation.PlannedOp, requireUIDs bool) error {
	if op == nil {
		return fmt.Errorf("friend touch sync operation is nil")
	}
	if op.TargetID != 0 || op.TargetUID != 0 || op.ItemID != 0 || op.Count != 0 ||
		op.FlowerID != 0 || op.VaseID != 0 || len(op.LandIDs) != 0 || len(op.SlotIDs) != 0 || len(op.FlowerIDs) != 0 ||
		plannedOpHasCyclicNoteTargets(op) {
		return fmt.Errorf("friend touch sync carries unexpected target fields")
	}
	if op.GoldCost != 0 || op.DiamondCost != 0 || len(op.ItemCost) != 0 {
		return fmt.Errorf("friend touch sync must be cost-free")
	}
	if requireUIDs && len(op.TargetUIDs) == 0 {
		return fmt.Errorf("friend touch sync requires at least one UID")
	}
	if !requireUIDs && len(op.TargetUIDs) != 0 {
		return fmt.Errorf("friend touch sync requires an empty UID list")
	}
	seen := make(map[int64]struct{}, len(op.TargetUIDs))
	for _, uid := range op.TargetUIDs {
		if uid <= 0 {
			return fmt.Errorf("friend touch sync contains an invalid UID")
		}
		if _, exists := seen[uid]; exists {
			return fmt.Errorf("friend touch sync contains a duplicate UID")
		}
		seen[uid] = struct{}{}
	}
	return nil
}
