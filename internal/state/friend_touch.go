package state

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"time"
)

const friendCoinItemID int32 = 1305

// FriendCoinItemID is the friendship coin used to buy extra pick quota.
func FriendCoinItemID() int32 { return friendCoinItemID }

// FriendOtherInfoView is namespace 110.1 frdOtherInfoMap entry.
type FriendOtherInfoView struct {
	IsSteal    bool  `json:"is_steal,omitempty"`
	IsAid      bool  `json:"is_aid,omitempty"`
	ObservedAt int64 `json:"observed_at_ms,omitempty"`
}

// FriendTouchConfig is parsed from catalog c_frd defaults.
type FriendTouchConfig struct {
	StealMax    int32
	PickMax     int32
	PickAddCost int32
}

// FriendTouchFriendView is one friend row for policy UI and planners.
type FriendTouchFriendView struct {
	UID                  int64  `json:"uid"`
	Name                 string `json:"name,omitempty"`
	StolenCount          int32  `json:"stolen_count,omitempty"`
	StealMax             int32  `json:"steal_max,omitempty"`
	StealLeft            int32  `json:"steal_left,omitempty"`
	CanSteal             bool   `json:"can_steal,omitempty"`
	ProfileObserved      bool   `json:"profile_observed,omitempty"`
	BaseStealMax         int32  `json:"base_steal_max,omitempty"`
	BoughtCount          int32  `json:"bought_count,omitempty"`
	QuotaObserved        bool   `json:"quota_observed,omitempty"`
	AvailabilityObserved bool   `json:"availability_observed,omitempty"`
}

// FriendTouchView is the session-scoped friend-touch state snapshot.
type FriendTouchView struct {
	StealObserved            bool
	UsedQuotaKnown           bool // effective per-friend usage for the day of this snapshot
	StealRTimeMs             int64
	StealMap                 map[int64]int32
	StealCntBuyMap           map[int64]int32
	StealCntBuyRTimeMs       int64
	StealCntBuyObserved      bool
	PurchaseQuotaSyncPending bool
	OtherInfo                map[int64]FriendOtherInfoView
	OtherInfoObserved        bool
	FriendUIDs               []int64
	FriendsObserved          bool
	Profiles                 map[int64]PearlCandidateProfile
	VisitUID                 int64
	// Time of the last complete land map. Changes to individual plots do not refresh it.
	VisitObservedAtMs int64
	VisitLands        map[int32]LandView
	Schedule          map[int64]FriendTouchSchedule
}

// FriendTouchSchedule tracks per-friend work within the current game session.
type FriendTouchSchedule struct {
	CheckedAtMs  int64
	VisitedAtMs  int64
	MaturityAtMs int64
}

func FriendTouchConfigFromCatalog() (FriendTouchConfig, bool) {
	raw, ok := StaticRow("c_frd", -1)
	if !ok {
		return FriendTouchConfig{}, false
	}
	var base struct {
		StealMax    int32 `json:"$stealMax"`
		PickMax     int32 `json:"$pickMax"`
		PickAddCost int32 `json:"$pickAddCost"`
	}
	if json.Unmarshal(raw, &base) != nil || base.StealMax <= 0 {
		return FriendTouchConfig{}, false
	}
	if base.PickMax <= 0 {
		base.PickMax = 10
	}
	if base.PickAddCost <= 0 {
		base.PickAddCost = 1
	}
	return FriendTouchConfig{
		StealMax:    base.StealMax,
		PickMax:     base.PickMax,
		PickAddCost: base.PickAddCost,
	}, true
}

func (s *State) applyFrdStealLocked(raw json.RawMessage) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		s.resetFriendVisitLocked()
		return
	}
	if rawSteal, ok := fields["0"]; ok {
		s.applyFrdStealObjectLocked(rawSteal)
	}
	if rawUsrLand, ok := fields["1"]; ok {
		s.applyFrdVisitUsrLandLocked(rawUsrLand)
	}
	if rawChg, ok := fields["2"]; ok {
		s.applyFrdVisitChgLandLocked(rawChg)
	}
}

// applyFrdHomeLocked applies IFrdHomeTot (namespace 133). The official client
// fetches a friend's current garden with frdHome.getFrdHomeInfo; namespace 111
// only owns pick counters and sparse post-pick land changes.
func (s *State) applyFrdHomeLocked(raw json.RawMessage) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		s.resetFriendVisitLocked()
		return
	}
	if rawUsrLand, ok := fields["0"]; ok {
		s.applyFrdVisitUsrLandLocked(rawUsrLand)
	}
}

func (s *State) applyFrdExtTotLocked(raw json.RawMessage) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return
	}
	if rawOther, ok := fields["1"]; ok {
		s.applyFrdExtOtherInfoLocked(rawOther)
	}
}

func (s *State) applyFrdStealObjectLocked(raw json.RawMessage) {
	if isJSONNull(raw) {
		s.frdStealObserved = false
		s.frdStealRTimeMs = 0
		s.frdStealMap = nil
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return
	}
	s.frdStealObserved = true
	if rawRTime, ok := fields["3"]; ok {
		ms, _ := readExactInt64Raw(rawRTime)
		receivedAt := time.UnixMilli(s.lastApplyMs)
		if ms > 0 && frdStealMapFresh(s.frdStealRTimeMs, receivedAt) && !frdStealMapFresh(ms, receivedAt) {
			// A snapshot dated outside today cannot replace today's confirmed usage.
			return
		}
		if s.frdStealRTimeMs > 0 && !frdStealMapFresh(s.frdStealRTimeMs, time.UnixMilli(ms)) {
			s.frdStealMap = nil
		}
		s.frdStealRTimeMs = ms
	}
	if rawMap, ok := fields["1"]; ok {
		if isJSONNull(rawMap) {
			s.frdStealMap = nil
		} else {
			parsed := parseInt64Int32Map(rawMap)
			if parsed == nil {
				s.frdStealObserved = false
				s.frdStealRTimeMs = 0
			}
			s.frdStealMap = parsed
		}
	}
}

func (s *State) resetFriendVisitLocked() {
	s.frdVisitUID = 0
	s.frdVisitAtMs = 0
	s.frdVisitLands = nil
}

func (s *State) applyFrdVisitUsrLandLocked(raw json.RawMessage) {
	// This object replaces the visited garden. A missing or unreadable full
	// map cannot establish that every plot is free of elves.
	s.resetFriendVisitLocked()
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return
	}
	uid, ok := readExactInt64Raw(fields["0"])
	if !ok || uid <= 0 {
		return
	}
	s.frdVisitUID = uid
	s.frdVisitLands = parseFriendLandMap(fields["1"])
	if s.frdVisitLands != nil {
		s.frdVisitAtMs = s.lastApplyMs
	}
}

func (s *State) applyFrdVisitChgLandLocked(raw json.RawMessage) {
	if isJSONNull(raw) || s.frdVisitLands == nil {
		return
	}
	parsed := parseFriendLandMap(raw)
	if parsed == nil {
		s.frdVisitLands = nil
		s.frdVisitAtMs = 0
		return
	}
	for landID, land := range parsed {
		if !land.Observed {
			delete(s.frdVisitLands, landID)
			continue
		}
		prev := s.frdVisitLands[landID]
		if prev.isFriendElfPlot() {
			sameFlower := land.FlowerID == 0 || prev.FlowerID == 0 || land.FlowerID == prev.FlowerID
			samePlantTime := land.PlantTimeMs == 0 || prev.PlantTimeMs == 0 || land.PlantTimeMs == prev.PlantTimeMs
			land.friendElfSeen = sameFlower && samePlantTime
		}
		s.frdVisitLands[landID] = land
	}
}

func parseFriendLandMap(raw json.RawMessage) map[int32]LandView {
	var asObject map[string]json.RawMessage
	if json.Unmarshal(raw, &asObject) != nil || asObject == nil {
		return nil
	}
	out := make(map[int32]LandView, len(asObject))
	for key, rawLand := range asObject {
		landID64, err := parseInt64Key(key)
		if err != nil || landID64 <= 0 || landID64 > int64(^uint32(0)>>1) || strconv.FormatInt(landID64, 10) != key {
			return nil
		}
		land := parseFriendLand(rawLand)
		if !land.Observed && !isJSONNull(rawLand) {
			return nil
		}
		out[int32(landID64)] = land
	}
	return out
}

// A null land is a deletion. Unreadable land data invalidates garden coverage.
// Missing optional elf fields on an otherwise valid ILand are the wire defaults.
func parseFriendLand(raw json.RawMessage) LandView {
	var fields map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&fields) != nil || fields == nil {
		return LandView{}
	}
	if field := fields["6"]; field != nil {
		id, ok := field.(json.Number)
		if !ok {
			return LandView{}
		}
		if _, err := strconv.ParseUint(id.String(), 10, 31); err != nil {
			return LandView{}
		}
	}
	land := FromPrimary(fields)
	if field := fields["8"]; field != nil {
		var count int
		switch uids := field.(type) {
		case []any:
			count = len(uids)
		case map[string]any:
			count = len(uids)
		case json.Number:
			if uids.String() != "0" {
				return LandView{}
			}
		default:
			return LandView{}
		}
		if count != len(land.ElvesStealUIDs) {
			return LandView{}
		}
	}
	return land
}

func (s *State) applyFrdExtOtherInfoLocked(raw json.RawMessage) {
	if isJSONNull(raw) {
		return
	}
	parsed := make(map[int64]FriendOtherInfoView)
	var asObject map[string]json.RawMessage
	if json.Unmarshal(raw, &asObject) != nil {
		return
	}
	for key, rawInfo := range asObject {
		uid, err := parseInt64Key(key)
		if err != nil || uid <= 0 {
			continue
		}
		var infoFields map[string]json.RawMessage
		if json.Unmarshal(rawInfo, &infoFields) != nil {
			continue
		}
		view := FriendOtherInfoView{ObservedAt: s.lastApplyMs}
		if rawSteal, ok := infoFields["0"]; ok {
			if v, ok := readExactInt32Raw(rawSteal); ok {
				view.IsSteal = v != 0
			}
		}
		if rawAid, ok := infoFields["1"]; ok {
			if v, ok := readInt64Raw(rawAid); ok {
				view.IsAid = v != 0
			}
		}
		parsed[uid] = view
	}
	if len(parsed) == 0 {
		return
	}
	if s.frdOtherInfo == nil {
		s.frdOtherInfo = make(map[int64]FriendOtherInfoView)
	}
	for uid, view := range parsed {
		s.frdOtherInfo[uid] = view
	}
	s.frdOtherInfoObserved = true
}

func friendPurchaseCounts(base map[string]json.RawMessage) (map[int64]int32, bool) {
	// The owner and full roster have already been validated. An omitted/null
	// field 104 in this snapshot is an observed empty purchase map.
	if raw := base["104"]; len(raw) != 0 && !isJSONNull(raw) {
		counts := parseInt64Int32Map(raw)
		return counts, counts != nil
	}
	return nil, true
}

func (s *State) applyFrdStealCntBuyLocked(snapshot *friendRelationSnapshot) {
	reset := snapshot.purchaseResetMs
	if reset <= 0 {
		return
	}
	receivedAt := time.UnixMilli(s.lastApplyMs)
	if frdStealMapFresh(s.frdStealCntBuyRTimeMs, receivedAt) && !frdStealMapFresh(reset, receivedAt) {
		return
	}
	s.frdStealCntBuyRTimeMs = reset
	s.frdStealCntBuyMap, s.frdStealCntBuyObserved = snapshot.purchases, snapshot.purchasesObserved
	if s.frdStealCntBuyObserved && s.frdStealCntBuyPendingDay == calendarDayID(time.UnixMilli(reset)) {
		s.frdStealCntBuyPendingDay = 0
	}
}

func parseInt64Int32Map(raw json.RawMessage) map[int64]int32 {
	var asObject map[string]json.RawMessage
	if json.Unmarshal(raw, &asObject) != nil {
		return nil
	}
	out := make(map[int64]int32, len(asObject))
	for key, rawValue := range asObject {
		uid, err := parseInt64Key(key)
		if err != nil || uid <= 0 {
			return nil
		}
		count, ok := readExactInt32Raw(rawValue)
		if !ok || count < 0 {
			return nil
		}
		out[uid] = count
	}
	return out
}

func parseInt64Key(key string) (int64, error) {
	return strconv.ParseInt(key, 10, 64)
}

func frdStealMapFresh(rTimeMs int64, now time.Time) bool {
	if rTimeMs <= 0 {
		return false
	}
	return calendarDayID(now) == calendarDayID(time.UnixMilli(rTimeMs))
}

func (s *State) friendUsedQuotaKnownLocked(now time.Time) bool {
	if !s.frdStealObserved || s.frdStealRTimeMs <= 0 {
		return false
	}
	if frdStealMapFresh(s.frdStealRTimeMs, now) {
		return true
	}
	// The client discards usage from before local midnight. Require a valid
	// millisecond date and an independent game record confirming today's date.
	usedDate := time.UnixMilli(s.frdStealRTimeMs)
	return usedDate.Year() >= 2000 && usedDate.Before(now) &&
		s.frdStealCntBuyObserved && frdStealMapFresh(s.frdStealCntBuyRTimeMs, now)
}

// FriendTouch returns a defensive snapshot for planners and query APIs.
func (s *State) FriendTouch(now time.Time) FriendTouchView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	purchasePending := s.frdStealCntBuyPendingDay == calendarDayID(now)
	view := FriendTouchView{
		StealObserved:            s.frdStealObserved,
		UsedQuotaKnown:           s.friendUsedQuotaKnownLocked(now),
		StealRTimeMs:             s.frdStealRTimeMs,
		StealCntBuyRTimeMs:       s.frdStealCntBuyRTimeMs,
		StealCntBuyObserved:      s.frdStealCntBuyObserved && !purchasePending,
		PurchaseQuotaSyncPending: purchasePending,
		OtherInfoObserved:        s.frdOtherInfoObserved,
		FriendsObserved:          s.friendRosterOwnedLocked(),
		FriendUIDs:               s.pearlFriendUIDsLocked(),
		VisitUID:                 s.frdVisitUID,
		VisitObservedAtMs:        s.frdVisitAtMs,
	}
	if frdStealMapFresh(s.frdStealRTimeMs, now) && len(s.frdStealMap) > 0 {
		view.StealMap = cloneInt64Int32Map(s.frdStealMap)
	}
	if view.UsedQuotaKnown && s.frdStealAckDay == calendarDayID(now) {
		if view.StealMap == nil {
			view.StealMap = cloneInt64Int32Map(s.frdStealAckUsed)
		} else {
			for uid, used := range s.frdStealAckUsed {
				view.StealMap[uid] = max(view.StealMap[uid], used)
			}
		}
	}
	if view.StealCntBuyObserved && frdStealMapFresh(s.frdStealCntBuyRTimeMs, now) && len(s.frdStealCntBuyMap) > 0 {
		view.StealCntBuyMap = cloneInt64Int32Map(s.frdStealCntBuyMap)
	}
	if len(s.frdOtherInfo) > 0 {
		view.OtherInfo = make(map[int64]FriendOtherInfoView, len(s.frdOtherInfo))
		for uid, info := range s.frdOtherInfo {
			view.OtherInfo[uid] = info
		}
	}
	if len(s.pearlProfiles) > 0 {
		view.Profiles = make(map[int64]PearlCandidateProfile, len(s.pearlProfiles))
		for uid, profile := range s.pearlProfiles {
			if profile != nil {
				view.Profiles[uid] = *profile
			}
		}
	}
	if len(s.frdVisitLands) > 0 {
		view.VisitLands = make(map[int32]LandView, len(s.frdVisitLands))
		for landID, land := range s.frdVisitLands {
			view.VisitLands[landID] = land
		}
	}
	if len(s.frdTouchSchedule) > 0 {
		view.Schedule = make(map[int64]FriendTouchSchedule, len(s.frdTouchSchedule))
		for uid, schedule := range s.frdTouchSchedule {
			view.Schedule[uid] = schedule
		}
	}
	return view
}

// NoteFriendTouchCheck rotates requested friends even when the server omits a row.
func (s *State) NoteFriendTouchCheck(uids []int64, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frdTouchSchedule == nil {
		s.frdTouchSchedule = make(map[int64]FriendTouchSchedule)
	}
	for _, uid := range uids {
		schedule := s.frdTouchSchedule[uid]
		schedule.CheckedAtMs = at.UnixMilli()
		s.frdTouchSchedule[uid] = schedule
	}
}

// NoteFriendTouchVisit records when this garden got its turn.
func (s *State) NoteFriendTouchVisit(uid int64, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frdTouchSchedule == nil {
		s.frdTouchSchedule = make(map[int64]FriendTouchSchedule)
	}
	schedule := s.frdTouchSchedule[uid]
	schedule.VisitedAtMs = at.UnixMilli()
	s.frdTouchSchedule[uid] = schedule
}

// NoteFriendTouchMaturity replaces the forecast from the most recent garden visit.
func (s *State) NoteFriendTouchMaturity(uid, readyAtMs int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frdTouchSchedule == nil {
		s.frdTouchSchedule = make(map[int64]FriendTouchSchedule)
	}
	schedule := s.frdTouchSchedule[uid]
	schedule.MaturityAtMs = readyAtMs
	s.frdTouchSchedule[uid] = schedule
}

// ReadyFriendStealLandID picks one stealable plot on the currently opened friend garden.
// New policy-aware code should use PickFriendStealLandIDWithSelection.
func ReadyFriendStealLandID(lands map[int32]LandView, now time.Time) (int32, bool) {
	return PickFriendStealLandID(lands, nil, 0, now)
}

// PickFriendStealLandID returns the most valuable available ordinary pick.
func PickFriendStealLandID(lands map[int32]LandView, inventory map[int32]int32, selfUID int64, now time.Time) (int32, bool) {
	return PickFriendStealLandIDWithSelection(lands, inventory, selfUID, now, FriendStealSelection{})
}

// FriendStealSelection is a catalog-level flower filter. At most one allow
// list is populated by policy normalization; the exclude list is independent.
type FriendStealSelection struct {
	MatureOnly       bool // exclude flowers that have not matured
	Qualities        []int32
	FlowerIDs        []int32
	ExcludeFlowerIDs []int32
}

// PickFriendStealLandIDWithSelection skips the entire garden when any plot
// shows elf evidence, then applies the configured ordinary flower filters.
func PickFriendStealLandIDWithSelection(lands map[int32]LandView, inventory map[int32]int32, selfUID int64, now time.Time, selection FriendStealSelection) (int32, bool) {
	for _, candidate := range FriendStealCandidates(lands, inventory, selfUID, now, selection) {
		if candidate.ReadyAtMs <= now.UnixMilli() {
			return candidate.LandID, true
		}
	}
	return 0, false
}

// FriendStealCandidate describes one pick from the observed crop. Value is
// the backpack base sale gold for one flower, or zero if unknown. It excludes
// the chance-based extra flower from skillPickExt. Crop yield limits whether
// a friend may take a flower from the owner's remaining stock.
type FriendStealCandidate struct {
	LandID    int32
	FlowerID  int32
	Value     int32
	ReadyAtMs int64 // zero when the server already marks the plot mature

	quality int32
	stock   int32
	level   int
}

// FriendStealCandidates ranks eligible ordinary flowers by per-pick value,
// including regrowing crops with an observed maturity time unless MatureOnly is set.
// Equal values favor ready or earlier-maturing flowers, then quality and stock order.
func FriendStealCandidates(lands map[int32]LandView, inventory map[int32]int32, selfUID int64, now time.Time, selection FriendStealSelection) []FriendStealCandidate {
	return friendStealCandidates(lands, inventory, selfUID, now, selection, false)
}

// NextFriendStealMaturity forecasts a revisit independently of value reservations.
func NextFriendStealMaturity(lands map[int32]LandView, selfUID int64, now time.Time, selection FriendStealSelection) int64 {
	selection.MatureOnly = false
	var next int64
	reset := NextCalendarDayReset(now).UnixMilli()
	for _, candidate := range friendStealCandidates(lands, nil, selfUID, now, selection, true) {
		if ready := candidate.ReadyAtMs; ready > now.UnixMilli() && ready < reset && (next == 0 || ready < next) {
			next = ready
		}
	}
	return next
}

func friendStealCandidates(lands map[int32]LandView, inventory map[int32]int32, selfUID int64, now time.Time, selection FriendStealSelection, includeUnpricedFuture bool) []FriendStealCandidate {
	if len(lands) == 0 || FriendGardenHasElf(lands) {
		return nil
	}
	qualities := positiveInt32Set(selection.Qualities)
	flowerIDs := positiveInt32Set(selection.FlowerIDs)
	excludedFlowerIDs := positiveInt32Set(selection.ExcludeFlowerIDs)
	nowMs := now.UnixMilli()
	candidates := make([]FriendStealCandidate, 0, len(lands))
	for landID, land := range lands {
		readyAtMs, ok := friendPickReadyAt(land, selfUID)
		if !ok {
			continue
		}
		flowerID := int32(land.FlowerID)
		quality := friendFlowerQuality(flowerID)
		if len(qualities) > 0 && !qualities[quality] {
			continue
		}
		if len(flowerIDs) > 0 && !flowerIDs[flowerID] {
			continue
		}
		if excludedFlowerIDs[flowerID] {
			continue
		}
		value := FlowerBaseSaleGold(flowerID)
		if readyAtMs > nowMs && (selection.MatureOnly || (value == 0 && !includeUnpricedFuture)) {
			continue
		}
		candidates = append(candidates, FriendStealCandidate{
			LandID:    landID,
			FlowerID:  flowerID,
			Value:     value,
			ReadyAtMs: readyAtMs,
			quality:   quality,
			stock:     inventory[flowerID],
			level:     land.Lvl,
		})
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		readyA, readyB := max(a.ReadyAtMs, nowMs), max(b.ReadyAtMs, nowMs)
		switch {
		case a.Value != b.Value:
			return a.Value > b.Value
		case readyA != readyB:
			return readyA < readyB
		case a.quality != b.quality:
			return a.quality > b.quality
		case a.stock != b.stock:
			return a.stock < b.stock
		case a.level != b.level:
			return a.level < b.level
		case a.FlowerID != b.FlowerID:
			return a.FlowerID < b.FlowerID
		default:
			return a.LandID < b.LandID
		}
	})
	return candidates
}

func positiveInt32Set(values []int32) map[int32]bool {
	if len(values) == 0 {
		return nil
	}
	out := make(map[int32]bool, len(values))
	for _, value := range values {
		if value > 0 {
			out[value] = true
		}
	}
	return out
}

func (land LandView) isFriendElfPlot() bool {
	// A picked elf can leave its UID history after its ID clears.
	return land.friendElfSeen || land.ElvesID != 0 || len(land.ElvesStealUIDs) > 0
}

// FriendGardenHasElf includes growing, already picked, and unselected plots.
func FriendGardenHasElf(lands map[int32]LandView) bool {
	for _, land := range lands {
		if land.isFriendElfPlot() {
			return true
		}
	}
	return false
}

func friendPickReadyAt(land LandView, selfUID int64) (int64, bool) {
	if !land.IsPlanted() {
		return 0, false
	}
	if selfUID > 0 && int64SliceContains(land.StealUIDs, selfUID) {
		return 0, false
	}
	yield, ok := FlowerLvlYieldByID(int32(land.FlowerID), int32(land.Lvl))
	if !ok || yield.CropGets-int32(len(land.StealUIDs)) <= yield.Left {
		return 0, false
	}
	switch land.State {
	case 3:
		return 0, true
	case 2:
		return land.NextTimeMs, land.NextTimeMs > 0
	default:
		return 0, false
	}
}

func friendFlowerQuality(flowerID int32) int32 {
	item, ok := ItemInfoByID(flowerID)
	if !ok {
		return 0
	}
	return item.Color
}

func int64SliceContains(values []int64, target int64) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

// MarkFriendTouchSkipEnter suppresses repeated friend-garden fetches until cooldown elapses.
func (s *State) MarkFriendTouchSkipEnter(uid int64, until time.Time) {
	if s == nil || uid <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frdStealSkipEnterUntil == nil {
		s.frdStealSkipEnterUntil = make(map[int64]int64)
	}
	s.frdStealSkipEnterUntil[uid] = until.UnixMilli()
}

// FriendTouchSkipEnter reports whether a friend-garden fetch should be deferred for uid.
func (s *State) FriendTouchSkipEnter(uid int64, now time.Time) bool {
	if s == nil || uid <= 0 {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	untilMs, ok := s.frdStealSkipEnterUntil[uid]
	return ok && untilMs > now.UnixMilli()
}

// ClearFriendTouchSkipEnter removes a garden-fetch cooldown after a successful steal.
func (s *State) ClearFriendTouchSkipEnter(uid int64) {
	if s == nil || uid <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.frdStealSkipEnterUntil, uid)
}

// FriendStealCounters returns current-day counters and independent observation
// flags for the used-attempt and bought-attempt maps.
func (s *State) FriendStealCounters(uid int64, now time.Time) (used, bought int32, usedObserved, boughtObserved bool) {
	if s == nil || uid <= 0 {
		return 0, 0, false, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	usedObserved = s.friendUsedQuotaKnownLocked(now)
	boughtObserved = s.frdStealCntBuyObserved && frdStealMapFresh(s.frdStealCntBuyRTimeMs, now) && s.frdStealCntBuyPendingDay != calendarDayID(now)
	if usedObserved && frdStealMapFresh(s.frdStealRTimeMs, now) {
		used = s.frdStealMap[uid]
	}
	if usedObserved && s.frdStealAckDay == calendarDayID(now) {
		used = max(used, s.frdStealAckUsed[uid])
	}
	if boughtObserved {
		bought = s.frdStealCntBuyMap[uid]
	}
	return used, bought, usedObserved, boughtObserved
}

// NoteFriendStealSuccess reconciles successful responses that omit their
// namespace-111 delta. It never lowers an authoritative counter.
func (s *State) NoteFriendStealSuccess(uid int64, landID int32, usedBefore int32, usedBeforeObserved bool, now time.Time) {
	if s == nil || uid <= 0 || landID <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteFriendStealUsedLocked(uid, usedBefore, usedBeforeObserved, now)
	if s.frdVisitUID != uid {
		return
	}
	land, exists := s.frdVisitLands[landID]
	if !exists || s.roleID <= 0 || int64SliceContains(land.StealUIDs, s.roleID) {
		return
	}
	land.StealUIDs = append(land.StealUIDs, s.roleID)
	s.frdVisitLands[landID] = land
}

// NoteFriendStealPurchase reconciles a successful purchase after its response
// has been applied. Only a dated relation snapshot can settle a purchase that
// spanned midnight.
func (s *State) NoteFriendStealPurchase(uid int64, boughtBefore int32, boughtBeforeObserved bool, startedAt, now time.Time, reply json.RawMessage) {
	if s == nil || uid <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if calendarDayID(startedAt) != calendarDayID(now) {
		var response struct {
			Friends json.RawMessage `json:"24"`
		}
		if json.Unmarshal(reply, &response) == nil && len(response.Friends) > 0 {
			snapshot := parsePearlFriends(response.Friends, s.roleID)
			if snapshot != nil && snapshot.purchasesObserved && frdStealMapFresh(snapshot.purchaseResetMs, now) {
				return
			}
		}
		// A separate push received before this ACK may predate the debit.
		// Require another snapshot before allowing any further coin spend.
		s.frdStealCntBuyPendingDay = calendarDayID(now)
		return
	}
	if !boughtBeforeObserved || !s.frdStealCntBuyObserved || !frdStealMapFresh(s.frdStealCntBuyRTimeMs, now) {
		return
	}
	if s.frdStealCntBuyMap == nil {
		s.frdStealCntBuyMap = make(map[int64]int32)
	}
	if minimum := boughtBefore + 1; s.frdStealCntBuyMap[uid] < minimum {
		s.frdStealCntBuyMap[uid] = minimum
	}
}

// FriendTouchFriends builds UI rows for all known friends.
func (s *State) FriendTouchFriends(now time.Time) []FriendTouchFriendView {
	cfg, ok := FriendTouchConfigFromCatalog()
	if !ok {
		cfg = FriendTouchConfig{StealMax: 10, PickMax: 10, PickAddCost: 1}
	}
	view := s.FriendTouch(now)
	out := make([]FriendTouchFriendView, 0, len(view.FriendUIDs))
	for _, uid := range view.FriendUIDs {
		profile := view.Profiles[uid]
		row := FriendTouchFriendView{
			UID:             uid,
			Name:            profile.Name,
			ProfileObserved: profile.ObservedAtMs > 0,
			StolenCount:     view.StealMap[uid],
			BaseStealMax:    cfg.StealMax,
			BoughtCount:     view.StealCntBuyMap[uid],
			StealMax:        cfg.StealMax + view.StealCntBuyMap[uid],
			StealLeft:       0,
			QuotaObserved:   friendTouchQuotaFresh(view, now),
		}
		if !row.QuotaObserved {
			row.StolenCount = 0
			row.StealMax = cfg.StealMax
			row.BoughtCount = 0
		}
		row.StealLeft = row.StealMax - row.StolenCount
		if row.StealLeft < 0 {
			row.StealLeft = 0
		}
		if info, exists := view.OtherInfo[uid]; exists {
			row.AvailabilityObserved = info.ObservedAt > 0 && now.UnixMilli()-info.ObservedAt <= (30*time.Second).Milliseconds()
			row.CanSteal = row.QuotaObserved && row.AvailabilityObserved && info.IsSteal && row.StealLeft > 0
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		ni, nj := out[i].Name, out[j].Name
		if ni == "" {
			ni = "\xff"
		}
		if nj == "" {
			nj = "\xff"
		}
		if ni != nj {
			return ni < nj
		}
		return out[i].UID < out[j].UID
	})
	return out
}

func friendTouchQuotaFresh(view FriendTouchView, now time.Time) bool {
	return view.UsedQuotaKnown && view.StealCntBuyObserved && frdStealMapFresh(view.StealCntBuyRTimeMs, now)
}

func cloneInt64Int32Map(in map[int64]int32) map[int64]int32 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[int64]int32, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
