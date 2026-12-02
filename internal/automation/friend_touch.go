package automation

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	pb "github.com/SilkageNet/mygardenworld/gen/mygardenworld/v1"
	"github.com/SilkageNet/mygardenworld/internal/babigame/clientproto"
	"github.com/SilkageNet/mygardenworld/internal/state"
)

const (
	friendTouchPriority     = int32(5530)
	friendTouchOtherInfoTTL = 30 * time.Second
	friendTouchVisitTTL     = 30 * time.Second
	friendTouchSyncBatch    = 50
	friendTouchMissingRetry = 30 * time.Second
)

type friendTouchTarget struct {
	UID   int64
	Count int32
}

// FixedFriendTouchExclusion returns the display name of a role excluded from
// all flower and elf picking, even when an account explicitly selects it.
func FixedFriendTouchExclusion(uid int64) string {
	switch uid {
	case 75485026103424:
		return "s3424.榴莲千层"
	case 49828537102482:
		return "s2482.顾依萱"
	}
	return ""
}

func friendTouchOperations(s *state.State, policy *pb.FriendStealPolicy, now time.Time) []PlannedOp {
	if s == nil || policy == nil || !policy.GetEnabled() {
		return nil
	}
	if policy.GetStealElves() {
		return []PlannedOp{unsupportedFriendElves()}
	}
	cfg, ok := state.FriendTouchConfigFromCatalog()
	if !ok {
		return []PlannedOp{blockedFriendTouch("好友摸花目录常量缺失，无法确认次数与友情币成本")}
	}
	view := s.FriendTouch(now)
	goal := friendTouchGoal()
	if !view.FriendsObserved {
		return []PlannedOp{friendTouchSyncOp(clientproto.RPCFrdEnter.String(), goal, "friend", "好友列表未同步，先拉取服务端好友关系", nil, friendTouchPriority+6)}
	}
	var purchaseSync []PlannedOp
	if view.PurchaseQuotaSyncPending {
		purchaseSync = []PlannedOp{friendTouchSyncOp(clientproto.RPCFrdEnter.String(), goal, "friend", "跨日购买摸花次数待确认，重新同步好友关系", nil, friendTouchPriority-1)}
	}

	targets := friendTouchTargets(policy, view, cfg, now)
	if len(targets) == 0 {
		return purchaseSync
	}
	if !view.UsedQuotaKnown {
		return append(purchaseSync, friendTouchVerificationOp(goal))
	}

	inventory := s.Inventory()
	selection := FriendFlowerSelection(policy)
	var ops []PlannedOp
	// Finish the open garden while its complete snapshot is fresh. A different
	// garden with a due forecast may go first. When revisits are needed, serve
	// the least recently visited garden first.
	sort.SliceStable(targets, func(i, j int) bool {
		a, b := targets[i].UID, targets[j].UID
		if dueA, dueB := friendTouchMaturityDue(view, a, now), friendTouchMaturityDue(view, b, now); dueA != dueB {
			return dueA
		}
		if freshA, freshB := friendTouchVisitFresh(view, a, now), friendTouchVisitFresh(view, b, now); freshA != freshB {
			return freshA
		}
		return view.Schedule[a].VisitedAtMs < view.Schedule[b].VisitedAtMs
	})
	var missingPurchaseQuota bool
	for _, target := range targets {
		if !friendTouchAvailabilityFresh(view, target.UID, now) || !view.OtherInfo[target.UID].IsSteal || view.StealMap[target.UID] >= target.Count {
			continue
		}
		available, budget := friendTouchAttempts(policy, cfg, view, inventory, target, now)
		if budget == 0 {
			if available == 0 && policy.GetAutoBuyTimes() && !friendTouchBuyMapFresh(view, now) {
				missingPurchaseQuota = true
			}
			continue
		}
		if !friendTouchVisitFresh(view, target.UID, now) {
			if s.FriendTouchSkipEnter(target.UID, now) {
				continue
			}
			ops = append(ops, friendTouchGardenOp(goal, view, target.UID, "同步好友花园，准备摸花"))
			break
		}
		pick, _ := friendTouchGardenChoice(view, inventory, s.RoleID(), now, selection, budget)
		if pick.LandID != 0 {
			ops = append(ops, friendTouchPickOp(goal, view, target, pick, cfg, available))
			break
		}
	}
	ops = append(ops, purchaseSync...)
	if uids := friendTouchOtherInfoUIDs(view, targets, now); len(uids) > 0 {
		sync := friendTouchSyncOp(clientproto.RPCFrdExtGetFrdOtherInfoByUids.String(), goal, "availability", "分批轮查好友可摸状态", firstUIDs(uids), friendTouchPriority-1)
		uid := uids[0]
		if friendTouchVisitFresh(view, uid, now) && (len(ops) == 0 || !friendTouchMaturityDue(view, ops[0].TargetUID, now)) {
			for _, target := range targets {
				if target.UID != uid {
					continue
				}
				_, budget := friendTouchAttempts(policy, cfg, view, inventory, target, now)
				if pick, _ := friendTouchGardenChoice(view, inventory, s.RoleID(), now, selection, budget); pick.LandID != 0 {
					sync.Priority = friendTouchPriority + 4
					sync.FriendVisitObservedAtMs = view.VisitObservedAtMs
				}
				break
			}
		}
		ops = append(ops, sync)
	}
	if uids := friendTouchProfileUIDs(view, targets); len(uids) > 0 {
		ops = append(ops, friendTouchSyncOp(clientproto.RPCOpptGetDetailOppts.String(), goal, "profile", "同步好友名称", firstUIDs(uids), friendTouchPriority-2))
	}
	if len(ops) == 0 && missingPurchaseQuota {
		ops = append(ops, blockedFriendTouch("今日额外摸花购买次数未同步，拒绝重复消耗友情币"))
	}
	return ops
}

// PlanOneFriendTouch returns the preferred operation for the current tick.
func PlanOneFriendTouch(s *state.State, policy *pb.FriendStealPolicy, now time.Time) (PlannedOp, bool) {
	ops := friendTouchOperations(s, policy, now)
	if len(ops) == 0 {
		return PlannedOp{}, false
	}
	return ops[0], true
}

func friendTouchPickOp(goal Goal, view state.FriendTouchView, target friendTouchTarget, pick state.FriendStealCandidate, cfg state.FriendTouchConfig, available int32) PlannedOp {
	label := friendTouchLabel(view, target.UID)
	flower := FriendTouchFlowerLabel(pick)
	var planned PlannedOp
	if available == 0 {
		reason := fmt.Sprintf("为好友 %s 的%s兑换 1 次摸花次数（友情币 %d）", label, flower, cfg.PickAddCost)
		planned = friendTouchBaseOp(clientproto.RPCFrdExtBuyStealCnt.String(), goal, "buy", reason, friendTouchPriority+1)
		planned.OperationID = planned.Kind + ":" + strconv.FormatInt(target.UID, 10)
		planned.ItemCost = map[int32]int32{state.FriendCoinItemID(): cfg.PickAddCost}
		planned.FeatureID = "plant.friend_steal_buy"
	} else {
		reason := fmt.Sprintf("向好友 %s 摸取%s，摸取前可用 %d 次", label, flower, min(available, target.Count-view.StealMap[target.UID]))
		planned = friendTouchBaseOp(clientproto.RPCFrdStealSteal.String(), goal, "steal", reason, friendTouchPriority)
		planned.OperationID = planned.Kind + ":" + strconv.FormatInt(target.UID, 10) + ":" + strconv.FormatInt(int64(pick.LandID), 10)
	}
	planned.TargetUID = target.UID
	planned.FriendVisitObservedAtMs = view.VisitObservedAtMs
	planned.TargetID = pick.LandID
	planned.FlowerID = pick.FlowerID
	planned.Count = 1
	return planned
}

func friendTouchGoal() Goal {
	return Goal{ID: "farm.friend_steal", Category: CategoryPlant, Domain: "farm.friend_steal", Label: "好友摸花", Priority: 55}
}

func friendTouchVerificationOp(goal Goal) PlannedOp {
	planned := friendTouchBaseOp(clientproto.RPCFrdStealEnterFrdSteal.String(), goal, "sync", "摸花校验状态未同步，先按客户端流程刷新今日次数", friendTouchPriority+4)
	planned.OperationID = clientproto.RPCFrdStealEnterFrdSteal.String() + ":friend_touch:verification"
	return planned
}

func friendTouchGardenOp(goal Goal, view state.FriendTouchView, uid int64, reason string) PlannedOp {
	planned := friendTouchBaseOp(clientproto.RPCFrdHomeGetFrdHomeInfo.String(), goal, "enter", fmt.Sprintf("%s %s", reason, friendTouchLabel(view, uid)), friendTouchPriority+3)
	planned.OperationID = clientproto.RPCFrdHomeGetFrdHomeInfo.String() + ":" + strconv.FormatInt(uid, 10)
	planned.TargetUID = uid
	return planned
}

func friendTouchMode(policy *pb.FriendStealPolicy) pb.SelectionMode {
	if policy == nil {
		return pb.SelectionMode_SELECTION_MODE_ALL
	}
	switch policy.GetFriendMode() {
	case pb.SelectionMode_SELECTION_MODE_SPECIFIC:
		return pb.SelectionMode_SELECTION_MODE_SPECIFIC
	case pb.SelectionMode_SELECTION_MODE_ALL:
		return pb.SelectionMode_SELECTION_MODE_ALL
	default:
		if len(policy.GetFriendCounts()) > 0 {
			return pb.SelectionMode_SELECTION_MODE_SPECIFIC
		}
		return pb.SelectionMode_SELECTION_MODE_ALL
	}
}

func friendTouchTargets(policy *pb.FriendStealPolicy, view state.FriendTouchView, cfg state.FriendTouchConfig, now time.Time) []friendTouchTarget {
	friendSet := make(map[int64]struct{}, len(view.FriendUIDs))
	for _, uid := range view.FriendUIDs {
		if uid > 0 {
			friendSet[uid] = struct{}{}
		}
	}
	excluded := make(map[int64]struct{}, len(policy.GetExcludeUids()))
	for _, uid := range policy.GetExcludeUids() {
		if uid > 0 {
			excluded[uid] = struct{}{}
		}
	}
	maxBuy := friendTouchBuyLimit(policy, cfg)
	out := make([]friendTouchTarget, 0, len(view.FriendUIDs))
	if friendTouchMode(policy) == pb.SelectionMode_SELECTION_MODE_SPECIFIC {
		for uid, count := range policy.GetFriendCounts() {
			if _, isFriend := friendSet[uid]; !isFriend || count <= 0 {
				continue
			}
			if _, skip := excluded[uid]; skip || FixedFriendTouchExclusion(uid) != "" {
				continue
			}
			if count > cfg.StealMax+maxBuy {
				count = cfg.StealMax + maxBuy
			}
			out = append(out, friendTouchTarget{UID: uid, Count: count})
		}
	} else {
		for _, uid := range view.FriendUIDs {
			if uid <= 0 {
				continue
			}
			if _, skip := excluded[uid]; skip || FixedFriendTouchExclusion(uid) != "" {
				continue
			}
			count := cfg.StealMax
			if policy.GetAutoBuyTimes() {
				count += maxBuy
			} else if friendTouchBuyMapFresh(view, now) {
				count += view.StealCntBuyMap[uid]
			}
			out = append(out, friendTouchTarget{UID: uid, Count: count})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UID < out[j].UID })
	return out
}

// FriendFlowerSelection returns the flower filter for ordinary friend picks.
func FriendFlowerSelection(policy *pb.FriendStealPolicy) state.FriendStealSelection {
	selection := state.FriendStealSelection{}
	if policy == nil {
		return selection
	}
	selection.MatureOnly = policy.PrioritizeValue != nil && !policy.GetPrioritizeValue()
	switch policy.GetMode() {
	case pb.SelectionMode_SELECTION_MODE_QUALITY:
		selection.Qualities = append([]int32(nil), policy.GetQualities()...)
	case pb.SelectionMode_SELECTION_MODE_SPECIFIC:
		selection.FlowerIDs = append([]int32(nil), policy.GetFlowerIds()...)
	case pb.SelectionMode_SELECTION_MODE_EXCLUDE:
		selection.ExcludeFlowerIDs = append([]int32(nil), policy.GetExcludeFlowerIds()...)
	}
	return selection
}

// The first count is already available. The allocation can also include attempts
// the current policy and observed coin balance allow this friend to buy today.
func friendTouchAttempts(policy *pb.FriendStealPolicy, cfg state.FriendTouchConfig, view state.FriendTouchView, inventory map[int32]int32, target friendTouchTarget, now time.Time) (available, budget int32) {
	bought := int32(0)
	purchasable := int32(0)
	if friendTouchBuyMapFresh(view, now) {
		bought = view.StealCntBuyMap[target.UID]
		if policy.GetAutoBuyTimes() && cfg.PickAddCost > 0 {
			purchasable = max(0, min(friendTouchBuyLimit(policy, cfg)-bought, inventory[state.FriendCoinItemID()]/cfg.PickAddCost))
		}
	}
	stolen := view.StealMap[target.UID]
	available = max(0, cfg.StealMax+bought-stolen)
	return available, max(0, min(target.Count-stolen, available+purchasable))
}

func friendTouchBuyLimit(policy *pb.FriendStealPolicy, cfg state.FriendTouchConfig) int32 {
	if limit := policy.GetMaxBuyPerFriend(); limit > 0 && limit < cfg.PickMax {
		return limit
	}
	return cfg.PickMax
}

// An eligible plot uses one attempt. A mature pick belongs in today's allocation
// if fewer than budget higher-value alternatives mature before the count resets.
func friendTouchGardenChoice(view state.FriendTouchView, inventory map[int32]int32, selfUID int64, now time.Time, selection state.FriendStealSelection, budget int32) (pick, wait state.FriendStealCandidate) {
	resetMs := state.NextCalendarDayReset(now).UnixMilli()
	nowMs := now.UnixMilli()
	for _, flower := range state.FriendStealCandidates(view.VisitLands, inventory, selfUID, now, selection) {
		if budget <= 0 {
			break
		}
		if flower.ReadyAtMs >= resetMs {
			continue
		}
		if flower.ReadyAtMs <= nowMs {
			return flower, state.FriendStealCandidate{}
		}
		budget--
		if wait.LandID == 0 || flower.ReadyAtMs < wait.ReadyAtMs {
			wait = flower
		}
	}
	return pick, wait
}

// FriendTouchFlowerLabel describes one flower using its reference sale price.
func FriendTouchFlowerLabel(flower state.FriendStealCandidate) string {
	if flower.Value <= 0 {
		return fmt.Sprintf("%s（售价未知）", state.FlowerName(flower.FlowerID))
	}
	return fmt.Sprintf("%s（每朵参考售价 %d 金币）", state.FlowerName(flower.FlowerID), flower.Value)
}

// FriendTouchVisitChoice lets the runner schedule the next visit using the
// same allocation that is rechecked immediately before a pick or purchase.
func FriendTouchVisitChoice(s *state.State, policy *pb.FriendStealPolicy, view state.FriendTouchView, now time.Time) (pick, wait state.FriendStealCandidate) {
	cfg, ok := state.FriendTouchConfigFromCatalog()
	if s == nil || !ok || !policy.GetEnabled() || !view.UsedQuotaKnown || !friendTouchVisitFresh(view, view.VisitUID, now) {
		return pick, wait
	}
	for _, target := range friendTouchTargets(policy, view, cfg, now) {
		if target.UID == view.VisitUID {
			inventory := s.Inventory()
			_, budget := friendTouchAttempts(policy, cfg, view, inventory, target, now)
			return friendTouchGardenChoice(view, inventory, s.RoleID(), now, FriendFlowerSelection(policy), budget)
		}
	}
	return pick, wait
}

func friendTouchProfileUIDs(view state.FriendTouchView, targets []friendTouchTarget) []int64 {
	out := make([]int64, 0, len(targets))
	for _, target := range targets {
		profile, exists := view.Profiles[target.UID]
		if !exists || profile.ObservedAtMs <= 0 || strings.TrimSpace(profile.Name) == "" {
			out = append(out, target.UID)
		}
	}
	return out
}

func friendTouchOtherInfoUIDs(view state.FriendTouchView, targets []friendTouchTarget, now time.Time) []int64 {
	out := make([]int64, 0, len(targets))
	for _, target := range targets {
		uid := target.UID
		if view.StealMap[uid] >= target.Count || friendTouchAvailabilityFresh(view, uid, now) {
			continue
		}
		last := view.Schedule[uid].CheckedAtMs
		if last > view.OtherInfo[uid].ObservedAt && now.UnixMilli()-last < friendTouchMissingRetry.Milliseconds() &&
			(!friendTouchMaturityDue(view, uid, now) || last >= view.Schedule[uid].MaturityAtMs) {
			continue
		}
		out = append(out, uid)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if dueA, dueB := friendTouchMaturityNeedsCheck(view, a, now), friendTouchMaturityNeedsCheck(view, b, now); dueA != dueB {
			return dueA
		}
		if freshA, freshB := friendTouchVisitFresh(view, a, now), friendTouchVisitFresh(view, b, now); freshA != freshB {
			return freshA
		}
		ageA := max(view.OtherInfo[a].ObservedAt, view.Schedule[a].CheckedAtMs)
		ageB := max(view.OtherInfo[b].ObservedAt, view.Schedule[b].CheckedAtMs)
		if ageA != ageB {
			return ageA < ageB
		}
		return a < b
	})
	return out
}

func friendTouchMaturityDue(view state.FriendTouchView, uid int64, now time.Time) bool {
	ready := view.Schedule[uid].MaturityAtMs
	return ready > 0 && ready <= now.UnixMilli()
}

func friendTouchAvailabilityFresh(view state.FriendTouchView, uid int64, now time.Time) bool {
	info := view.OtherInfo[uid]
	return friendTouchInfoFresh(info.ObservedAt, now) && (info.IsSteal || !friendTouchMaturityNeedsCheck(view, uid, now))
}

func friendTouchMaturityNeedsCheck(view state.FriendTouchView, uid int64, now time.Time) bool {
	return friendTouchMaturityDue(view, uid, now) && view.OtherInfo[uid].ObservedAt < view.Schedule[uid].MaturityAtMs
}

func firstUIDs(uids []int64) []int64 {
	if len(uids) > friendTouchSyncBatch {
		uids = uids[:friendTouchSyncBatch]
	}
	return append([]int64(nil), uids...)
}

// FriendTouchStealMapFresh reports whether the server supplied today's used-attempt state.
func FriendTouchStealMapFresh(view state.FriendTouchView, now time.Time) bool {
	return view.StealObserved && view.StealRTimeMs > 0 && calendarDayID(now) == calendarDayID(time.UnixMilli(view.StealRTimeMs))
}

func friendTouchBuyMapFresh(view state.FriendTouchView, now time.Time) bool {
	return view.StealCntBuyObserved && view.StealCntBuyRTimeMs > 0 && calendarDayID(now) == calendarDayID(time.UnixMilli(view.StealCntBuyRTimeMs))
}

func friendTouchInfoFresh(observedAtMs int64, now time.Time) bool {
	return observedAtMs > 0 && now.UnixMilli()-observedAtMs <= friendTouchOtherInfoTTL.Milliseconds()
}

func friendTouchVisitFresh(view state.FriendTouchView, uid int64, now time.Time) bool {
	return view.VisitUID == uid && view.VisitObservedAtMs > 0 && now.UnixMilli()-view.VisitObservedAtMs <= friendTouchVisitTTL.Milliseconds()
}

func friendTouchLabel(view state.FriendTouchView, uid int64) string {
	if profile, ok := view.Profiles[uid]; ok && strings.TrimSpace(profile.Name) != "" {
		return profile.Name
	}
	return strconv.FormatInt(uid, 10)
}

func friendTouchSyncOp(kind string, goal Goal, source, reason string, uids []int64, priority int32) PlannedOp {
	planned := friendTouchBaseOp(kind, goal, "sync", reason, priority)
	planned.OperationID = kind + ":friend_touch:" + source
	planned.TargetUIDs = append([]int64(nil), uids...)
	return planned
}

func friendTouchBaseOp(kind string, goal Goal, action, reason string, priority int32) PlannedOp {
	return PlannedOp{
		OperationID: kind,
		GoalID:      goal.ID,
		Kind:        kind,
		Lane:        LaneSide,
		FeatureID:   "plant.friend_steal",
		Category:    goal.Category,
		Label:       goal.Label,
		Domain:      goal.Domain,
		Action:      action,
		Reason:      reason,
		Priority:    priority,
		Status:      PlanStatusManaged,
		Executable:  true,
	}
}

func blockedFriendTouch(reason string) PlannedOp {
	planned := markerOp(CategoryPlant, "farm.friend_steal", "steal", reason, friendTouchPriority)
	planned.FeatureID = "plant.friend_steal"
	planned.Status = PlanStatusBlocked
	planned.Executable = false
	planned.BlockedReasons = []string{reason}
	return planned
}

func unsupportedFriendElves() PlannedOp {
	reason := "请在花灵种植与协助中开启指定好友花灵摸取并选择好友"
	planned := markerOp(CategoryPlant, "farm.friend_steal", "steal_elves", reason, friendTouchPriority+1)
	planned.FeatureID = "plant.friend_steal_elves"
	planned.Status = PlanStatusAdapterMissing
	planned.Executable = false
	planned.BlockedReasons = []string{reason}
	return planned
}

// ValidateFriendTouchMutation checks the selected target immediately before
// sending. Scheduling changes for other friends do not invalidate this pick.
func ValidateFriendTouchMutation(s *state.State, policy *pb.FriendStealPolicy, queued *PlannedOp, now time.Time) error {
	if queued == nil {
		return fmt.Errorf("好友摸花操作为空")
	}
	if queued.Kind != clientproto.RPCFrdStealSteal.String() && queued.Kind != clientproto.RPCFrdExtBuyStealCnt.String() {
		return nil
	}
	cfg, ok := state.FriendTouchConfigFromCatalog()
	if s == nil || !ok || !policy.GetEnabled() || policy.GetStealElves() {
		return fmt.Errorf("好友摸花前置状态已变化")
	}
	view := s.FriendTouch(now)
	uid := queued.TargetUID
	if !view.FriendsObserved || !view.UsedQuotaKnown || !friendTouchAvailabilityFresh(view, uid, now) ||
		!view.OtherInfo[uid].IsSteal || !friendTouchVisitFresh(view, uid, now) {
		return fmt.Errorf("好友摸花前置状态已变化")
	}
	for _, target := range friendTouchTargets(policy, view, cfg, now) {
		if target.UID != uid {
			continue
		}
		inventory := s.Inventory()
		available, budget := friendTouchAttempts(policy, cfg, view, inventory, target, now)
		pick, _ := friendTouchGardenChoice(view, inventory, s.RoleID(), now, FriendFlowerSelection(policy), budget)
		if pick.LandID != 0 {
			current := friendTouchPickOp(friendTouchGoal(), view, target, pick, cfg, available)
			if current.Kind == queued.Kind && current.TargetID == queued.TargetID && current.FlowerID == queued.FlowerID &&
				current.Count == queued.Count && sameFriendTouchItemCost(current.ItemCost, queued.ItemCost) {
				return nil
			}
		}
		break
	}
	return fmt.Errorf("好友摸花目标已变化：计划=%s/%d/%d", queued.Kind, uid, queued.TargetID)
}

func sameFriendTouchItemCost(a, b map[int32]int32) bool {
	if len(a) != len(b) {
		return false
	}
	for itemID, count := range a {
		if b[itemID] != count {
			return false
		}
	}
	return true
}

func calendarDayID(now time.Time) int32 {
	local := now.In(time.FixedZone("Asia/Shanghai", 8*60*60))
	return int32(local.Year()*10000 + int(local.Month())*100 + local.Day())
}
