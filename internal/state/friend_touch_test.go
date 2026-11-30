package state

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

func TestApplyFrdStealAndFriendTouchFriends(t *testing.T) {
	s := New()
	now := time.Date(2026, 8, 24, 12, 0, 0, 0, gameDayLocation())
	nowMs := strconv.FormatInt(now.UnixMilli(), 10)
	s.ApplyV(json.RawMessage(`{"7":{"0":{"0":100}}}`))
	s.ApplyV(json.RawMessage(`{"24":{"0":{"0":100,"9":` + nowMs + `,"104":{"2001":2}},"1":[{"0":100,"1":2001},{"0":100,"1":2002}]}}`))
	s.ApplyV(json.RawMessage(`{"28":{"5":[{"0":2001,"1":"阿花","4":20},{"0":2002,"1":"阿明","4":18}]}}`))
	s.ApplyV(json.RawMessage(`{"111":{"0":{"0":100,"1":{"2001":3},"3":` + nowMs + `}}}`))
	s.ApplyV(json.RawMessage(`{"110":{"1":{"2001":{"0":1},"2002":{"0":0}}}}`))

	friends := s.FriendTouchFriends(now)
	if len(friends) != 2 {
		t.Fatalf("friends=%d, want 2", len(friends))
	}
	if friends[0].Name != "阿花" && friends[1].Name != "阿花" {
		t.Fatalf("missing friend name: %+v", friends)
	}
	var picked FriendTouchFriendView
	for _, friend := range friends {
		if friend.UID == 2001 {
			picked = friend
		}
	}
	if picked.StolenCount != 3 {
		t.Fatalf("stolen=%d, want 3", picked.StolenCount)
	}
	if picked.StealMax != 12 {
		t.Fatalf("max=%d, want 12 (10 base + 2 bought)", picked.StealMax)
	}
	if !picked.CanSteal {
		t.Fatalf("expected can steal for uid 2001")
	}
}

func TestFriendTouchPurchaseMapOmittedIsObservedEmpty(t *testing.T) {
	s := New()
	now := time.Now()
	s.ApplyV(json.RawMessage(`{"24":{"0":{"0":100,"9":` + strconv.FormatInt(now.UnixMilli(), 10) + `},"1":[]}}`))
	view := s.FriendTouch(now)
	if !view.StealCntBuyObserved {
		t.Fatal("full namespace-24 base with omitted field 104 must mean observed empty purchases")
	}
	if len(view.StealCntBuyMap) != 0 {
		t.Fatalf("unexpected purchase map: %+v", view.StealCntBuyMap)
	}
}

func TestPickFriendStealLandIDPrefersQualityAndStock(t *testing.T) {
	now := time.Now()
	lands := map[int32]LandView{
		11: {FlowerID: 23001, State: 3, Lvl: 1, Observed: true},
		12: {FlowerID: 23002, State: 3, Lvl: 1, Observed: true},
	}
	inventory := map[int32]int32{23001: 5, 23002: 50}
	landID, ok := PickFriendStealLandID(lands, inventory, 100, now)
	if !ok || landID != 11 {
		t.Fatalf("land=%d ok=%v, want 11", landID, ok)
	}
}

func TestPickFriendStealLandIDSkipsAlreadyStolenPlot(t *testing.T) {
	now := time.Now()
	lands := map[int32]LandView{
		11: {FlowerID: 23002, State: 3, Lvl: 10, Observed: true, StealUIDs: []int64{100}},
		12: {FlowerID: 23001, State: 3, Lvl: 1, Observed: true},
	}
	landID, ok := PickFriendStealLandID(lands, nil, 100, now)
	if !ok || landID != 12 {
		t.Fatalf("land=%d ok=%v, want 12", landID, ok)
	}
}

func TestPickFriendStealLandIDAppliesPolicySelection(t *testing.T) {
	now := time.Now()
	lands := map[int32]LandView{
		11: {FlowerID: 23001, State: 3, Lvl: 1},
		12: {FlowerID: 23002, State: 3, Lvl: 1},
	}
	landID, ok := PickFriendStealLandIDWithSelection(lands, nil, 100, now, FriendStealSelection{FlowerIDs: []int32{23002}})
	if !ok || landID != 12 {
		t.Fatalf("specific flower selection got land=%d ok=%v", landID, ok)
	}
	if _, ok := PickFriendStealLandIDWithSelection(lands, nil, 100, now, FriendStealSelection{ExcludeFlowerIDs: []int32{23001, 23002}}); ok {
		t.Fatal("excluded flowers must not be selected")
	}
}

func TestPickFriendStealLandIDRespectsOwnerReserve(t *testing.T) {
	now := time.Now()
	lands := map[int32]LandView{
		// Level 1 has cropGets=2 and left=1, so one previous friend pick
		// exhausts this plot even when the current account is not in stealUids.
		11: {FlowerID: 23001, State: 3, Lvl: 1, StealUIDs: []int64{999}},
		12: {FlowerID: 23002, State: 3, Lvl: 1},
	}
	landID, ok := PickFriendStealLandID(lands, nil, 100, now)
	if !ok || landID != 12 {
		t.Fatalf("land=%d ok=%v, want reserve-safe land 12", landID, ok)
	}
}

func TestPickFriendStealLandIDChecksWholeGarden(t *testing.T) {
	const ordinaryLand = `{"0":23001,"1":3,"2":1}`
	for _, tc := range []struct {
		name string
		land string
		want int32
	}{
		{"omitted elf fields", ordinaryLand, 11},
		{"explicitly no elf", `{"0":23001,"1":3,"2":1,"6":0,"8":[]}`, 11},
		{"zero elf fields", `{"0":23001,"1":3,"2":1,"6":0,"8":0}`, 11},
		{"null elf fields", `{"0":23001,"1":3,"2":1,"6":null,"8":null}`, 11},
		{"elf present", `{"0":23001,"1":3,"2":1,"6":7001}`, 0},
		{"elf on growing plot", `{"0":23001,"1":2,"2":1,"6":7001}`, 0},
		{"elf on depleted plot", `{"0":23001,"1":3,"2":1,"4":[100],"6":7001}`, 0},
		{"elf already picked", `{"0":23001,"1":3,"2":1,"6":7001,"8":[999]}`, 0},
		{"elf history after ID clears", `{"0":23001,"1":3,"2":1,"6":0,"8":[999]}`, 0},
		{"unreadable elf id", `{"0":23001,"1":3,"2":1,"6":"?"}`, 0},
		{"unreadable elf history", `{"0":23001,"1":3,"2":1,"8":[null]}`, 0},
		{"removed land", `null`, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			s.ApplyV(json.RawMessage(`{"133":{"0":{"0":2001,"1":{"11":` + ordinaryLand + `,"12":` + ordinaryLand + `}}}}`))
			s.ApplyV(json.RawMessage(`{"111":{"2":{"11":` + tc.land + `}}}`))
			now := time.Now()
			lands := s.FriendTouch(now).VisitLands
			if got, ok := PickFriendStealLandID(lands, nil, 100, now); ok != (tc.want > 0) || got != tc.want {
				t.Fatalf("picked %d, want %d (lands %+v)", got, tc.want, lands)
			}
		})
	}
}

func TestApplyFrdHomeGarden(t *testing.T) {
	s := New()
	s.ApplyV(json.RawMessage(`{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1,"6":7001,"8":[999]}}}}}`))
	view := s.FriendTouch(time.Now())
	land := view.VisitLands[11]
	if view.VisitUID != 2001 || land.FlowerID != 23001 || land.Lvl != 1 || land.ElvesID != 7001 || len(land.ElvesStealUIDs) != 1 || land.ElvesStealUIDs[0] != 999 {
		t.Fatalf("unexpected frdHome snapshot: uid=%d land=%+v", view.VisitUID, land)
	}
}

func TestFriendElfPlotAfterVisitUpdate(t *testing.T) {
	const elfVisit = `{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1,"6":7001,"7":100}}}}}`
	for _, tc := range []struct {
		name   string
		update string
		pick   bool
	}{
		{"same crop sparse change", `{"111":{"2":{"11":{"0":23001,"1":3,"2":1,"7":100}}}}`, false},
		{"same crop empty elf fields", `{"111":{"2":{"11":{"0":23001,"1":3,"2":1,"6":null,"8":0}}}}`, false},
		{"crop age omitted", `{"111":{"2":{"11":{"0":23001,"1":3,"2":1}}}}`, false},
		{"replanted crop", `{"111":{"2":{"11":{"0":23001,"1":3,"2":1,"7":200}}}}`, true},
		{"different flower", `{"111":{"2":{"11":{"0":23002,"1":3,"2":1}}}}`, true},
		{"full visit", `{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			s.ApplyV(json.RawMessage(elfVisit))
			s.ApplyV(json.RawMessage(tc.update))
			now := time.Now()
			lands := s.FriendTouch(now).VisitLands
			if _, ok := PickFriendStealLandID(lands, nil, 100, now); ok != tc.pick {
				t.Fatalf("ordinary pick = %v, want %v (lands %+v)", ok, tc.pick, lands)
			}
			if _, _, ok := PickFriendStealElvesLand(lands, now); ok {
				t.Fatal("an old elf ID survived an update omitting it")
			}
		})
	}
}

func TestFriendLandMalformedUpdateClearsCachedTarget(t *testing.T) {
	for _, update := range []string{
		`{"111":{"2":true}}`,
		`{"111":{"2":{"other":{"6":7001}}}}`,
		`{"133":null}`,
		`{"133":{"0":null}}`,
		`{"133":{"0":{"0":2001}}}`,
		`{"133":{"0":{"0":2001,"1":null}}}`,
		`{"133":{"0":{"0":2001,"1":"?"}}}`,
		`{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1},"12":{"6":"?"}}}}}`,
	} {
		s := New()
		s.ApplyV([]byte(`{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`))
		s.ApplyV([]byte(update))
		s.ApplyV([]byte(`{"111":{"2":{"11":{"0":23001,"1":3,"2":1}}}}`))
		now := time.Now()
		view := s.FriendTouch(now)
		if _, ok := PickFriendStealLandID(view.VisitLands, nil, 100, now); ok || view.VisitObservedAtMs != 0 {
			t.Fatalf("malformed update %s left previous visit eligible", update)
		}
	}
}

func TestFriendGardenFullObservationExpiresDespiteSparseChanges(t *testing.T) {
	s := New()
	s.ApplyV([]byte(`{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`))
	s.frdVisitAtMs = time.Now().Add(-time.Minute).UnixMilli()
	fullVisit := s.frdVisitAtMs
	s.ApplyV([]byte(`{"111":{"2":{"11":{"0":23001,"1":3,"2":1},"12":{"6":7001}}}}`))
	view := s.FriendTouch(time.Now())
	if view.VisitObservedAtMs != fullVisit || !FriendGardenHasElf(view.VisitLands) {
		t.Fatalf("sparse update must veto without renewing full observation: %+v", view)
	}

	s.ResetPearlHireObservations()
	s.ApplyV([]byte(`{"111":{"2":{"11":{"0":23001,"1":3,"2":1}}}}`))
	view = s.FriendTouch(time.Now())
	if view.VisitObservedAtMs != 0 || len(view.VisitLands) != 0 {
		t.Fatalf("a new session requires its own full garden visit: %+v", view)
	}
}

func TestFriendStealSuccessReconcilesOmittedDelta(t *testing.T) {
	s := New()
	now := time.Now()
	nowText := strconv.FormatInt(now.UnixMilli(), 10)
	s.ApplyV(json.RawMessage(`{"7":{"0":{"0":100}},"24":{"0":{"0":100,"9":` + nowText + `,"104":{}},"1":[]},"111":{"0":{"1":{"2001":2},"3":` + nowText + `}},"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`))
	used, bought, usedObserved, boughtObserved := s.FriendStealCounters(2001, now)
	if used != 2 || bought != 0 || !usedObserved || !boughtObserved {
		t.Fatalf("unexpected counters before reconcile: %d/%d %v/%v", used, bought, usedObserved, boughtObserved)
	}
	s.NoteFriendStealSuccess(2001, 11, used, usedObserved, now)
	s.NoteFriendStealPurchase(2001, bought, boughtObserved, now)
	used, bought, _, _ = s.FriendStealCounters(2001, now)
	if used != 3 || bought != 1 {
		t.Fatalf("omitted deltas not reconciled: used=%d bought=%d", used, bought)
	}
	if _, ok := PickFriendStealLandID(s.FriendTouch(now).VisitLands, nil, 100, now); ok {
		t.Fatal("locally reconciled land must not be selected again")
	}
}
