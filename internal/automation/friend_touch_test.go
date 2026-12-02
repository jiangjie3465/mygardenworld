package automation

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/SilkageNet/mygardenworld/gen/mygardenworld/v1"
	"github.com/SilkageNet/mygardenworld/internal/babigame/clientproto"
	"github.com/SilkageNet/mygardenworld/internal/state"
)

func TestFriendTouchPlansStealAfterSync(t *testing.T) {
	s := state.New()
	policy := &pb.FriendStealPolicy{
		Enabled:      true,
		FriendMode:   pb.SelectionMode_SELECTION_MODE_SPECIFIC,
		FriendCounts: map[int64]int32{2001: 5},
	}
	now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: 1})

	op, ok := PlanOneFriendTouch(s, policy, now)
	if !ok {
		t.Fatal("expected enter garden op")
	}
	if op.Kind != clientproto.RPCFrdHomeGetFrdHomeInfo.String() || op.TargetUID != 2001 {
		t.Fatalf("want getFrdHomeInfo, got %+v", op)
	}

	s.ApplyV([]byte(`{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1},"12":{"0":23002,"1":1,"2":1}}}}}`))
	now = time.Now()
	op, ok = PlanOneFriendTouch(s, policy, now)
	if !ok {
		t.Fatal("expected steal op")
	}
	if op.Kind != clientproto.RPCFrdStealSteal.String() || op.TargetUID != 2001 || op.TargetID != 11 {
		t.Fatalf("want frdSteal.steal land 11, got %+v", op)
	}
}

func TestFriendTouchSkipsWholeElfGardenAndKeepsLooking(t *testing.T) {
	const elf = `{"0":23002,"1":3,"2":1,"6":110132}`
	const ordinary = `{"0":23001,"1":3,"2":1}`
	for _, tc := range []struct {
		name     string
		lands    string
		wantKind string
		wantUID  int64
		wantLand int32
	}{
		{"ordinary garden", `"12":` + ordinary, clientproto.RPCFrdStealSteal.String(), 2001, 12},
		{"mixed garden", `"11":` + elf + `,"12":` + ordinary, clientproto.RPCFrdHomeGetFrdHomeInfo.String(), 2002, 0},
		{"elf-only garden", `"11":` + elf, clientproto.RPCFrdHomeGetFrdHomeInfo.String(), 2002, 0},
		{"previously picked elf", `"11":{"0":23001,"1":3,"2":1,"8":[999]}`, clientproto.RPCFrdHomeGetFrdHomeInfo.String(), 2002, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := state.New()
			now := applyFriendTouchFixture(s, []int64{2001, 2002}, map[int64]bool{2001: true, 2002: true}, nil)
			s.ApplyV([]byte(`{"133":{"0":{"0":2001,"1":{` + tc.lands + `}}}}`))
			policy := &pb.FriendStealPolicy{Enabled: true, Mode: pb.SelectionMode_SELECTION_MODE_SPECIFIC, FlowerIds: []int32{23001}}
			op, ok := PlanOneFriendTouch(s, policy, now)
			if !ok || op.Kind != tc.wantKind || op.TargetUID != tc.wantUID || op.TargetID != tc.wantLand {
				t.Fatalf("got %+v ok=%v, want %s uid=%d land=%d", op, ok, tc.wantKind, tc.wantUID, tc.wantLand)
			}
		})
	}
}

func TestFriendTouchSyncsFriendsFirst(t *testing.T) {
	s := state.New()
	now := time.Now()
	policy := &pb.FriendStealPolicy{
		Enabled:      true,
		FriendMode:   pb.SelectionMode_SELECTION_MODE_SPECIFIC,
		FriendCounts: map[int64]int32{2001: 1},
	}
	op, ok := PlanOneFriendTouch(s, policy, now)
	if !ok || op.Kind != clientproto.RPCFrdEnter.String() {
		t.Fatalf("want frd.enter, got %+v ok=%v", op, ok)
	}
}

func TestFriendTouchVerifiesFeatureBeforeAvailability(t *testing.T) {
	s := state.New()
	now := time.Now()
	nowMs := formatInt(now.UnixMilli())
	s.ApplyV([]byte(`{"7":{"0":{"0":100}},"24":{"0":{"0":100,"9":` + nowMs + `},"1":[{"0":100,"1":2001}]},"28":{"5":[{"0":2001,"1":"好友2001","4":20}]}}`))
	policy := &pb.FriendStealPolicy{Enabled: true, FriendMode: pb.SelectionMode_SELECTION_MODE_ALL}

	op, ok := PlanOneFriendTouch(s, policy, now)
	if !ok || op.Kind != clientproto.RPCFrdStealEnterFrdSteal.String() || op.TargetUID != 0 || len(op.TargetUIDs) != 0 {
		t.Fatalf("want global enterFrdSteal verification, got %+v ok=%v", op, ok)
	}
}

func TestFriendTouchUsesFreeAttemptAfterConfirmedDayChange(t *testing.T) {
	for _, tc := range []struct {
		name, extraPlot string
		pick            bool
	}{
		{"ordinary flowers", "", true},
		{"whole garden has elf", `,"13":{"0":23001,"1":3,"2":1,"6":7001}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := state.New()
			now := time.Now()
			s.ApplyV([]byte(fmt.Sprintf(`{"7":{"0":{"0":100}},"24":{"0":{"0":100,"9":%d},"1":[{"0":100,"1":2001}]},"28":{"5":[{"0":2001,"1":"好友","4":20}]},"110":{"1":{"2001":{"0":1}}},"111":{"0":{"1":{"2001":10},"3":%d}},"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1}%s}}}}`, now.UnixMilli(), now.AddDate(0, 0, -1).UnixMilli(), tc.extraPlot)))
			policy := &pb.FriendStealPolicy{Enabled: true, AutoBuyTimes: true, FriendCounts: map[int64]int32{2001: 1}}
			op, ok := PlanOneFriendTouch(s, policy, now)
			if tc.pick != (ok && op.Kind == clientproto.RPCFrdStealSteal.String()) {
				t.Fatalf("unexpected operation: %+v", op)
			}
			if tc.pick {
				if op.FriendVisitObservedAtMs <= 0 {
					t.Fatal("ready pick lost its garden observation")
				}
				if err := ValidateFriendTouchMutation(s, policy, &op, now); err != nil {
					t.Fatal(err)
				}
				s.NoteFriendStealSuccess(2001, 11, 0, true, now)
				if err := ValidateFriendTouchMutation(s, policy, &op, now); err == nil {
					t.Fatal("quota consumed but pick still allowed")
				}
			}
		})
	}
}

func TestFriendTouchRechecksOpenReadyGardenBeforeItsSnapshotExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := state.New()
		policy := &pb.FriendStealPolicy{Enabled: true}
		applyFriendTouchFixture(s, []int64{2001, 2002}, map[int64]bool{2001: true}, nil)
		time.Sleep(29 * time.Second)
		s.ApplyV([]byte(`{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`))
		visit := time.Now().UnixMilli()
		time.Sleep(2 * time.Second)
		op, ok := PlanOneFriendTouch(s, policy, time.Now())
		if !ok || op.Kind != clientproto.RPCFrdExtGetFrdOtherInfoByUids.String() || op.TargetUIDs[0] != 2001 || op.FriendVisitObservedAtMs != visit {
			t.Fatalf("expected focused status recheck: %+v", op)
		}
		s.ApplyV([]byte(`{"110":{"1":{"2001":{"0":1}}}}`))
		op, ok = PlanOneFriendTouch(s, policy, time.Now())
		if !ok || op.Kind != clientproto.RPCFrdStealSteal.String() || op.TargetUID != 2001 || op.FriendVisitObservedAtMs != visit {
			t.Fatalf("expected continuation in the same garden: %+v", op)
		}
	})
}

func TestFriendTouchRoundRobinWith139Friends(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := state.New()
		policy := &pb.FriendStealPolicy{Enabled: true}
		uids := make([]int64, 139)
		for i := range uids {
			uids[i] = 2001 + int64(i)
		}
		applyFriendTouchFixture(s, uids, nil, nil)
		time.Sleep(31 * time.Second)
		for i, newFriends := range []int{50, 50, 39} {
			now := time.Now()
			ops := friendTouchOperations(s, policy, now)
			sync := ops[len(ops)-1]
			if sync.Kind != clientproto.RPCFrdExtGetFrdOtherInfoByUids.String() || len(sync.TargetUIDs) < newFriends || len(sync.TargetUIDs) > 50 {
				t.Fatalf("batch %d did not round-robin: %+v", i+1, ops)
			}
			for j, uid := range sync.TargetUIDs[:newFriends] {
				if uid != uids[i*50+j] {
					t.Fatalf("batch %d revisited a friend before scanning the rest: %v", i+1, sync.TargetUIDs)
				}
			}
			s.NoteFriendTouchCheck(sync.TargetUIDs, now)
			if i == 0 {
				// An incomplete response must still let later batches run.
				s.ApplyV([]byte(`{"110":{"1":{"2050":{"0":1}}}}`))
				s.ApplyV([]byte(`{"133":{"0":{"0":2050,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`))
				pick, ok := PlanOneFriendTouch(s, policy, now)
				if !ok || pick.TargetUID != 2050 || pick.Kind != clientproto.RPCFrdStealSteal.String() {
					t.Fatalf("a ready friend was blocked by unsynced friends: %+v", pick)
				}
				if err := ValidateFriendTouchMutation(s, policy, &pick, now); err != nil {
					t.Fatalf("unrelated unsynced friends blocked a valid pick: %v", err)
				}
			}
			time.Sleep(20 * time.Second)
		}
	})
}

func TestFriendTouchKeepsOpenGardenThenRotates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := state.New()
		policy := &pb.FriendStealPolicy{Enabled: true}
		now := applyFriendTouchFixture(s, []int64{2001, 2002, 2003}, map[int64]bool{2001: true, 2002: true, 2003: true}, nil)
		s.ApplyV([]byte(`{"133":{"0":{"0":2002,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`))
		s.NoteFriendTouchVisit(2002, now)
		op, ok := PlanOneFriendTouch(s, policy, now)
		if !ok || op.Kind != clientproto.RPCFrdStealSteal.String() || op.TargetUID != 2002 {
			t.Fatalf("expected open garden to keep its turn, got %+v", op)
		}

		s.NoteFriendTouchMaturity(2003, now.UnixMilli()+1)
		time.Sleep(time.Millisecond)
		due, ok := PlanOneFriendTouch(s, policy, time.Now())
		if !ok || due.Kind != clientproto.RPCFrdHomeGetFrdHomeInfo.String() || due.TargetUID != 2003 {
			t.Fatalf("expected due maturity to get the next visit, got %+v", due)
		}
		if err := ValidateFriendTouchMutation(s, policy, &op, time.Now()); err != nil {
			t.Fatalf("another friend's maturity invalidated already planned pick: %v", err)
		}
	})
}

func TestFriendTouchDisabledDoesNotSyncFriendList(t *testing.T) {
	s := state.New()
	now := time.Now()
	ops := friendTouchOperations(s, &pb.FriendStealPolicy{Enabled: false}, now)
	if len(ops) != 0 {
		t.Fatalf("disabled friend touch must be a no-op, got %+v", ops)
	}
}

func TestFriendTouchDoesNotRefreshObservedProfileOnShortTTL(t *testing.T) {
	// A real 23:59 fixture plus one minute correctly requests new-day quota
	// verification. That is unrelated to this profile/dynamic TTL assertion.
	synctest.Test(t, testFriendTouchObservedProfileShortTTL)
}

func testFriendTouchObservedProfileShortTTL(t *testing.T) {
	s := state.New()
	now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: 0})
	policy := &pb.FriendStealPolicy{Enabled: true, FriendMode: pb.SelectionMode_SELECTION_MODE_ALL}
	op, ok := PlanOneFriendTouch(s, policy, now.Add(time.Minute))
	if !ok || op.Kind != clientproto.RPCFrdExtGetFrdOtherInfoByUids.String() {
		t.Fatalf("observed names must not refresh on dynamic-state TTL, got %+v ok=%v", op, ok)
	}
}

func TestFriendTouchAllModeSkipsExcluded(t *testing.T) {
	s := state.New()
	policy := &pb.FriendStealPolicy{
		Enabled:     true,
		FriendMode:  pb.SelectionMode_SELECTION_MODE_ALL,
		ExcludeUids: []int64{2001},
	}
	now := applyFriendTouchFixture(s, []int64{2001, 2002}, map[int64]bool{2001: true, 2002: true}, map[int64]int32{2001: 0, 2002: 0})

	op, ok := PlanOneFriendTouch(s, policy, now)
	if !ok {
		t.Fatal("expected enter garden op")
	}
	if op.Kind != clientproto.RPCFrdHomeGetFrdHomeInfo.String() || op.TargetUID != 2002 {
		t.Fatalf("want enter uid 2002, got %+v", op)
	}
}

func TestFriendTouchSpecificRespectsExclude(t *testing.T) {
	s := state.New()
	policy := &pb.FriendStealPolicy{
		Enabled:      true,
		FriendMode:   pb.SelectionMode_SELECTION_MODE_SPECIFIC,
		FriendCounts: map[int64]int32{2001: 5, 2002: 5},
		ExcludeUids:  []int64{2001},
	}
	now := applyFriendTouchFixture(s, []int64{2001, 2002}, map[int64]bool{2001: true, 2002: true}, map[int64]int32{2001: 0, 2002: 0})

	op, ok := PlanOneFriendTouch(s, policy, now)
	if !ok {
		t.Fatal("expected enter garden op")
	}
	if op.TargetUID != 2002 || op.Kind != clientproto.RPCFrdHomeGetFrdHomeInfo.String() {
		t.Fatalf("want enter uid 2002, got %+v", op)
	}
}

func TestFriendPickingFixedExclusions(t *testing.T) {
	const durian, gu, other int64 = 75485026103424, 49828537102482, 95389933104247
	for _, tc := range []struct {
		name    string
		mode    pb.SelectionMode
		friends []int64
		visit   int64
		wantUID int64
	}{
		{"all skips durian with mature flowers", pb.SelectionMode_SELECTION_MODE_ALL, []int64{durian}, durian, 0},
		{"saved selection skips gu with mature flowers", pb.SelectionMode_SELECTION_MODE_SPECIFIC, []int64{gu}, gu, 0},
		{"all continues to next friend", pb.SelectionMode_SELECTION_MODE_ALL, []int64{gu, durian, other}, gu, other},
		{"saved selection continues to next friend", pb.SelectionMode_SELECTION_MODE_SPECIFIC, []int64{gu, durian, other}, durian, other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := state.New()
			now := applyFriendTouchFixture(s, tc.friends, map[int64]bool{gu: true, durian: true, other: true}, nil)
			s.ApplyV([]byte(`{"133":{"0":{"0":` + formatInt(tc.visit) + `,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`))
			policy := &pb.FriendStealPolicy{Enabled: true, FriendMode: tc.mode, FriendCounts: map[int64]int32{gu: 11, durian: 11, other: 11}, AutoBuyTimes: true}
			op, ok := PlanOneFriendTouch(s, policy, now)
			if ok != (tc.wantUID != 0) || op.TargetUID != tc.wantUID || ok && op.Kind != clientproto.RPCFrdHomeGetFrdHomeInfo.String() {
				t.Fatalf("ordinary picker: got %+v ok=%v, want next friend %d", op, ok, tc.wantUID)
			}

			s.ApplyV([]byte(`{"111":{"2":{"11":{"0":23331,"1":3,"6":110132,"8":[]}}}}`))
			plant := &pb.PlantPolicy{ElvesPlant: &pb.ElvesPlantPolicy{StealFriendElvesEnabled: true, FriendUids: tc.friends}}
			op, ok = PlanOneFriendStealElves(s, plant, now)
			if ok != (tc.wantUID != 0) || op.TargetUID != tc.wantUID || ok && op.Kind != clientproto.RPCFrdHomeGetFrdHomeInfo.String() {
				t.Fatalf("independent elf picker: got %+v ok=%v, want next friend %d", op, ok, tc.wantUID)
			}
		})
	}
}

func TestFriendTouchSkipsNonStealableFriend(t *testing.T) {
	s := state.New()
	policy := &pb.FriendStealPolicy{
		Enabled:    true,
		FriendMode: pb.SelectionMode_SELECTION_MODE_ALL,
	}
	now := applyFriendTouchFixture(s, []int64{2001, 2002}, map[int64]bool{2001: false, 2002: true}, map[int64]int32{2001: 0, 2002: 0})

	op, ok := PlanOneFriendTouch(s, policy, now)
	if !ok {
		t.Fatal("expected enter garden op")
	}
	if op.TargetUID != 2002 || op.Kind != clientproto.RPCFrdHomeGetFrdHomeInfo.String() {
		t.Fatalf("want enter uid 2002, got %+v", op)
	}
}

func TestFriendTouchNoOpWhenNobodyStealable(t *testing.T) {
	s := state.New()
	policy := &pb.FriendStealPolicy{
		Enabled:    true,
		FriendMode: pb.SelectionMode_SELECTION_MODE_ALL,
	}
	now := applyFriendTouchFixture(s, []int64{2001, 2002}, map[int64]bool{2001: false, 2002: false}, map[int64]int32{2001: 0, 2002: 0})

	if op, ok := PlanOneFriendTouch(s, policy, now); ok {
		t.Fatalf("expected no op, got %+v", op)
	}
}

func TestFriendTouchEqualValuePrefersLowerStock(t *testing.T) {
	s := state.New()
	s.ApplyV([]byte(`{"7":{"0":{"0":100,"1":{"23001":5,"23002":50}}}}`))
	policy := &pb.FriendStealPolicy{
		Enabled:      true,
		FriendMode:   pb.SelectionMode_SELECTION_MODE_SPECIFIC,
		FriendCounts: map[int64]int32{2001: 1},
	}
	now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: 0})
	s.ApplyV([]byte(`{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1},"12":{"0":23002,"1":3,"2":1}}}}}`))

	op, ok := PlanOneFriendTouch(s, policy, now)
	if !ok {
		t.Fatal("expected steal op")
	}
	if op.Kind != clientproto.RPCFrdStealSteal.String() || op.TargetID != 11 {
		t.Fatalf("want lower-stock land 11 for equal prices, got %+v", op)
	}
}

func TestFriendTouchAllocatesAttemptsByValueAndMaturity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		target   int32
		used     int32
		coins    int32
		autoBuy  bool
		matures  string
		flower   int32
		wantLand int32 // zero means hold the remaining attempt
		wantBuy  bool
	}{
		{"mature high value wins", 1, 0, 0, false, "now", 23011, 12, false},
		{"only remaining attempt waits", 10, 9, 0, false, "later", 23011, 0, false},
		{"specific target limits plentiful quota", 1, 0, 0, false, "later", 23011, 0, false},
		{"two attempts can cover both", 10, 8, 0, false, "later", 23011, 11, false},
		{"equal value is picked now", 1, 0, 0, false, "later", 23002, 11, false},
		{"flower matures at reset", 1, 0, 0, false, "reset", 23011, 11, false},
		{"flower belongs to tomorrow", 1, 0, 0, false, "tomorrow", 23011, 11, false},
		{"existing attempt plus affordable extra", 11, 9, 1, true, "later", 23011, 11, false},
		{"unaffordable extra does not inflate capacity", 11, 9, 0, true, "later", 23011, 0, false},
		{"last affordable purchase waits", 12, 10, 1, true, "later", 23011, 0, false},
		{"paid opportunity must be mature", 11, 10, 1, true, "now", 23011, 12, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := state.New()
				policy := &pb.FriendStealPolicy{Enabled: true, FriendMode: pb.SelectionMode_SELECTION_MODE_SPECIFIC,
					FriendCounts: map[int64]int32{2001: tc.target}, AutoBuyTimes: tc.autoBuy}
				now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: tc.used})
				s.ApplyV([]byte(fmt.Sprintf(`{"7":{"0":{"0":100,"32":{"1305":%d}}}}`, tc.coins)))
				maturity := map[string]time.Time{
					"now": now, "later": now.Add(time.Minute),
					"reset": state.NextCalendarDayReset(now), "tomorrow": state.NextCalendarDayReset(now).Add(time.Hour),
				}[tc.matures]
				s.ApplyV([]byte(fmt.Sprintf(`{"133":{"0":{"0":2001,"1":{
					"11":{"0":23001,"1":3,"2":1},"12":{"0":%d,"1":2,"2":1,"5":%d}
				}}}}`, tc.flower, maturity.UnixMilli())))
				op, ok := PlanOneFriendTouch(s, policy, now)
				if tc.wantLand == 0 {
					if ok {
						t.Fatalf("expected to save the last attempt, got %+v", op)
					}
					_, wait := FriendTouchVisitChoice(s, policy, s.FriendTouch(now), now)
					if wait.LandID != 12 || wait.ReadyAtMs != maturity.UnixMilli() {
						t.Fatalf("reserved flower %+v, want plot 12 at %v", wait, maturity)
					}
					return
				}
				wantKind := clientproto.RPCFrdStealSteal.String()
				if tc.wantBuy {
					wantKind = clientproto.RPCFrdExtBuyStealCnt.String()
				}
				wantFlower := int32(23001)
				if tc.wantLand == 12 {
					wantFlower = tc.flower
				}
				if !ok || op.TargetID != tc.wantLand || op.FlowerID != wantFlower || op.Kind != wantKind ||
					!strings.Contains(op.Reason, "参考售价") || !strings.Contains(op.Reason, state.FlowerName(wantFlower)) {
					t.Fatalf("unexpected selection: %+v", op)
				}
			})
		})
	}
}

func TestFriendTouchValuePreferenceWithOneAttempt(t *testing.T) {
	for _, tc := range []struct {
		name       string
		preference *bool
		wantPick   int32
		wantWait   int32
	}{
		{"default reserves attempt", nil, 0, 12},
		{"enabled reserves attempt", new(true), 0, 12},
		{"disabled picks highest-priced mature flower", new(false), 13, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := state.New()
			now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: 9})
			policy := &pb.FriendStealPolicy{Enabled: true, PrioritizeValue: tc.preference}
			s.ApplyV([]byte(fmt.Sprintf(`{"133":{"0":{"0":2001,"1":{
				"11":{"0":23001,"1":3,"2":1},"12":{"0":23020,"1":2,"2":1,"5":%d},
				"13":{"0":23011,"1":3,"2":1}
			}}}}`, now.Add(time.Minute).UnixMilli())))
			pick, wait := FriendTouchVisitChoice(s, policy, s.FriendTouch(now), now)
			if pick.LandID != tc.wantPick || wait.LandID != tc.wantWait {
				t.Fatalf("got pick %d, wait %d", pick.LandID, wait.LandID)
			}
			op, planned := PlanOneFriendTouch(s, policy, now)
			if planned != (tc.wantPick != 0) || op.TargetID != tc.wantPick {
				t.Fatalf("unexpected operation %+v (planned %v)", op, planned)
			}
		})
	}
}

func TestFriendTouchReevaluatesFreshGardenDuringWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := state.New()
		now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: 9})
		ready := now.Add(2 * time.Minute)
		policy := &pb.FriendStealPolicy{Enabled: true}
		s.ApplyV([]byte(fmt.Sprintf(`{"133":{"0":{"0":2001,"1":{
			"11":{"0":23001,"1":3,"2":1},"12":{"0":23011,"1":2,"2":1,"5":%d}
		}}}}`, ready.UnixMilli())))
		s.MarkFriendTouchSkipEnter(2001, ready)
		if op, ok := PlanOneFriendTouch(s, policy, now); ok {
			t.Fatalf("planned before reserved flower was ready: %+v", op)
		}
		s.ApplyV([]byte(`{"111":{"2":{"12":{"0":0,"1":0}}}}`))
		op, ok := PlanOneFriendTouch(s, policy, now)
		if !ok || op.TargetID != 11 || op.Kind != clientproto.RPCFrdStealSteal.String() {
			t.Fatalf("expected the remaining flower after the unripe crop disappeared, got %+v", op)
		}
	})
}

func TestFriendTouchRechecksPricedCropEvenWhenLandIDIsUnchanged(t *testing.T) {
	for _, used := range []int32{0, 10} {
		t.Run(fmt.Sprintf("used_%d", used), func(t *testing.T) {
			s := state.New()
			policy := &pb.FriendStealPolicy{Enabled: true, AutoBuyTimes: true}
			now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: used})
			s.ApplyV([]byte(`{"7":{"0":{"0":100,"32":{"1305":1}}},"133":{"0":{"0":2001,"1":{"11":{"0":23011,"1":3,"2":1}}}}}`))
			op, ok := PlanOneFriendTouch(s, policy, now)
			if !ok || op.FlowerID != 23011 {
				t.Fatalf("expected planned rose pick or purchase: %+v", op)
			}
			s.ApplyV([]byte(`{"111":{"2":{"11":{"0":23001,"1":3,"2":1}}}}`))
			if err := ValidateFriendTouchMutation(s, policy, &op, now); err == nil {
				t.Fatal("queued operation for the more valuable crop passed after replacement")
			}
		})
	}
}

func TestFriendTouchAutoBuyIsReachableAndCostsFriendCoin(t *testing.T) {
	s := state.New()
	policy := &pb.FriendStealPolicy{
		Enabled:         true,
		FriendMode:      pb.SelectionMode_SELECTION_MODE_SPECIFIC,
		FriendCounts:    map[int64]int32{2001: 11},
		AutoBuyTimes:    true,
		MaxBuyPerFriend: 1,
	}
	now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: 10})
	s.ApplyV([]byte(`{"7":{"0":{"0":100,"32":{"1305":5}}}}`))

	op, ok := PlanOneFriendTouch(s, policy, now)
	if !ok || op.Kind != clientproto.RPCFrdHomeGetFrdHomeInfo.String() || op.TargetUID != 2001 {
		t.Fatalf("want fresh garden before buying an attempt, got %+v ok=%v", op, ok)
	}
	s.ApplyV([]byte(`{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`))
	op, ok = PlanOneFriendTouch(s, policy, now)
	if !ok || op.Kind != clientproto.RPCFrdExtBuyStealCnt.String() {
		t.Fatalf("want reachable buyStealCnt, got %+v ok=%v", op, ok)
	}
	if op.TargetUID != 2001 || op.Count != 1 || op.ItemCost[state.FriendCoinItemID()] != 1 || op.DiamondCost != 0 {
		t.Fatalf("unsafe buy operation: %+v", op)
	}
	s.ApplyV([]byte(`{"111":{"2":{"12":{"0":23002,"1":1,"2":1,"6":110132}}}}`))
	if err := ValidateFriendTouchMutation(s, policy, &op, now); err == nil {
		t.Fatal("queued purchase should fail preflight when another plot grows an elf")
	}
	if op, ok := PlanOneFriendTouch(s, policy, now); ok {
		t.Fatalf("buying an attempt for a mixed garden: %+v", op)
	}
}

func TestFriendTouchSyncsAmbiguousPurchaseWithoutBlockingFreePicks(t *testing.T) {
	for _, tc := range []struct {
		name         string
		otherCanPick bool
		openGarden   int64
	}{
		{"only paid target is available", false, 2001},
		{"other friend has a free pick", true, 2002},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := state.New()
			policy := &pb.FriendStealPolicy{Enabled: true, AutoBuyTimes: true, MaxBuyPerFriend: 1}
			now := applyFriendTouchFixture(s, []int64{2001, 2002}, map[int64]bool{2001: true, 2002: tc.otherCanPick}, map[int64]int32{2001: 10})
			s.ApplyV([]byte(fmt.Sprintf(`{"7":{"0":{"0":100,"32":{"1305":5}}},"133":{"0":{"0":%d,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`, tc.openGarden)))
			s.NoteFriendStealPurchase(2001, 4, true, now.AddDate(0, 0, -1), now, []byte(`{}`))

			ops := friendTouchOperations(s, policy, now)
			if tc.otherCanPick {
				if len(ops) == 0 || ops[0].Kind != clientproto.RPCFrdStealSteal.String() || ops[0].TargetUID != 2002 {
					t.Fatalf("missing preferred free pick: %+v", ops)
				}
				if err := ValidateFriendTouchMutation(s, policy, &ops[0], now); err != nil {
					t.Fatalf("free pick failed its send-time checks: %v", err)
				}
				ops = ops[1:]
			}
			if len(ops) != 1 || ops[0].Kind != clientproto.RPCFrdEnter.String() || !ops[0].Executable || len(ops[0].ItemCost) != 0 {
				t.Fatalf("expected one read-only relation sync while purchase is unconfirmed: %+v", ops)
			}

			s.ApplyV([]byte(fmt.Sprintf(`{"24":{"0":{"0":100,"9":%d,"104":{"2001":1}},"1":[{"0":100,"1":2001},{"0":100,"1":2002}]}}`, now.UnixMilli())))
			ops = friendTouchOperations(s, policy, now)
			if len(ops) != 1 || ops[0].Kind != clientproto.RPCFrdStealSteal.String() || ops[0].TargetUID != tc.openGarden {
				t.Fatalf("expected a pick after authoritative relation sync: %+v", ops)
			}
		})
	}
}

func TestFriendTouchSpecificIgnoresUIDOutsideObservedRoster(t *testing.T) {
	s := state.New()
	policy := &pb.FriendStealPolicy{
		Enabled:      true,
		FriendMode:   pb.SelectionMode_SELECTION_MODE_SPECIFIC,
		FriendCounts: map[int64]int32{9999: 1},
	}
	now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: 0})
	if op, ok := PlanOneFriendTouch(s, policy, now); ok {
		t.Fatalf("non-friend UID must not be queried or entered: %+v", op)
	}
}

func TestFriendTouchEmptyVisitDoesNotMutatePlannerState(t *testing.T) {
	s := state.New()
	policy := &pb.FriendStealPolicy{Enabled: true, FriendMode: pb.SelectionMode_SELECTION_MODE_ALL}
	now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, map[int64]int32{2001: 0})
	s.ApplyV([]byte(`{"133":{"0":{"0":2001,"1":{}}}}`))
	if op, ok := PlanOneFriendTouch(s, policy, now); ok {
		t.Fatalf("empty observed garden should be a no-op, got %+v", op)
	}
	if s.FriendTouchSkipEnter(2001, now) {
		t.Fatal("pure planner must not write friend enter cooldown")
	}
}

func TestFriendTouchElvesFailsClosed(t *testing.T) {
	s := state.New()
	policy := &pb.FriendStealPolicy{Enabled: true, StealElves: true}
	op, ok := PlanOneFriendTouch(s, policy, time.Now())
	if !ok || op.Executable || op.Status != PlanStatusAdapterMissing || op.FeatureID != "plant.friend_steal_elves" {
		t.Fatalf("stealElves must stay explicitly unsupported: %+v ok=%v", op, ok)
	}
}

func TestValidateFriendTouchMutationRejectsChangedLand(t *testing.T) {
	for _, tc := range []struct {
		name    string
		changed string
	}{
		{"already picked", `{"0":23001,"1":3,"2":1,"4":[100]}`},
		{"elf appeared", `{"0":23001,"1":3,"2":1,"6":110132}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := state.New()
			policy := &pb.FriendStealPolicy{Enabled: true}
			now := applyFriendTouchFixture(s, []int64{2001}, map[int64]bool{2001: true}, nil)
			s.ApplyV([]byte(`{"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1}}}}}`))
			op, ok := PlanOneFriendTouch(s, policy, now)
			if !ok || op.Kind != clientproto.RPCFrdStealSteal.String() {
				t.Fatalf("want queued steal, got %+v ok=%v", op, ok)
			}
			s.ApplyV([]byte(`{"111":{"2":{"11":` + tc.changed + `}}}`))
			if err := ValidateFriendTouchMutation(s, policy, &op, now); err == nil {
				t.Fatal("stale queued land should fail preflight")
			}
		})
	}
}

func applyFriendTouchFixture(s *state.State, friendUIDs []int64, canSteal map[int64]bool, stolen map[int64]int32) time.Time {
	relations := ""
	profiles := ""
	other := ""
	stealMap := ""
	for i, uid := range friendUIDs {
		if i > 0 {
			relations += ","
			profiles += ","
			other += ","
			stealMap += ","
		}
		uidText := formatInt(uid)
		relations += `{"0":100,"1":` + uidText + `}`
		profiles += `{"0":` + uidText + `,"1":"好友` + uidText + `","4":20}`
		stealFlag := "0"
		if canSteal[uid] {
			stealFlag = "1"
		}
		other += `"` + uidText + `":{"0":` + stealFlag + `}`
		stealMap += `"` + uidText + `":` + strconv.FormatInt(int64(stolen[uid]), 10)
	}
	s.ApplyV([]byte(`{"7":{"0":{"0":100}}}`))
	now := time.Now()
	nowMs := formatInt(now.UnixMilli())
	s.ApplyV([]byte(`{"24":{"0":{"0":100,"9":` + nowMs + `},"1":[` + relations + `]}}`))
	s.ApplyV([]byte(`{"28":{"5":[` + profiles + `]}}`))
	s.ApplyV([]byte(`{"110":{"1":{` + other + `}}}`))
	s.ApplyV([]byte(`{"111":{"0":{"0":100,"1":{` + stealMap + `},"3":` + nowMs + `}}}`))
	return time.Now()
}

func formatInt(v int64) string {
	return strconv.FormatInt(v, 10)
}
