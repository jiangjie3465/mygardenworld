package runner

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/SilkageNet/mygardenworld/gen/mygardenworld/v1"
	"github.com/SilkageNet/mygardenworld/internal/automation"
	"github.com/SilkageNet/mygardenworld/internal/babigame/clientproto"
)

func TestFriendTouchSkipsElfGardensAndFinishesOrdinaryFlowers(t *testing.T) {
	r := newOperationEventTestRunner()
	r.bus = NewBus()
	r.policy = automation.DefaultPolicy()
	friend := r.policy.Plant.FriendSteal
	friend.Enabled = true
	friend.Mode = pb.SelectionMode_SELECTION_MODE_SPECIFIC
	friend.FlowerIds = []int32{23001}
	now := time.Now()
	r.state.ApplyV([]byte(fmt.Sprintf(`{
		"7":{"0":{"0":100}},
		"24":{"0":{"0":100,"9":%d},"1":[{"0":100,"1":2001},{"0":100,"1":2002},{"0":100,"1":2003}]},
		"28":{"5":[{"0":2001,"1":"甲","4":20},{"0":2002,"1":"乙","4":20},{"0":2003,"1":"丙","4":20}]},
		"110":{"1":{"2001":{"0":1},"2002":{"0":1},"2003":{"0":1}}},
		"111":{"0":{"0":100,"1":{},"3":%d}}
	}`, now.UnixMilli(), now.UnixMilli())))

	for _, step := range []struct {
		kind       clientproto.RPCName
		uid        int64
		land       int32
		lands      string
		skippedElf bool
	}{
		{clientproto.RPCFrdHomeGetFrdHomeInfo, 2001, 0, `{"10":{"0":23002,"1":1,"2":1,"6":110132},"11":{"0":23001,"1":3,"2":1}}`, true},
		{clientproto.RPCFrdHomeGetFrdHomeInfo, 2002, 0, `{"20":{"0":23001,"1":3,"2":1,"8":[99]},"21":{"0":23001,"1":3,"2":1}}`, true},
		{clientproto.RPCFrdHomeGetFrdHomeInfo, 2003, 0, `{"31":{"0":23001,"1":3,"2":1},"32":{"0":23001,"1":3,"2":1},"33":{"0":23002,"1":3,"2":1}}`, false},
		{clientproto.RPCFrdStealSteal, 2003, 31, "", false},
		{clientproto.RPCFrdStealSteal, 2003, 32, "", false},
	} {
		op, ok := automation.PlanOneFriendTouch(r.state, friend, now)
		if !ok || op.Kind != step.kind.String() || op.TargetUID != step.uid || op.TargetID != step.land {
			t.Fatalf("want %s uid=%d land=%d, got %+v", step.kind, step.uid, step.land, op)
		}
		if step.lands != "" {
			r.state.ApplyV([]byte(fmt.Sprintf(`{"133":{"0":{"0":%d,"1":%s}}}`, step.uid, step.lands)))
		}
		r.handleOperationSuccess(t.Context(), operationResult{operationAttempt: operationAttempt{op: &op, startedAt: now}, finishedAt: time.Now()})
		event := r.bus.recentEvents[len(r.bus.recentEvents)-1]
		if strings.Contains(event.Message, "已跳过整位好友") != step.skippedElf {
			t.Fatalf("unexpected event for %d: %s", step.uid, event.Message)
		}
		if step.kind == clientproto.RPCFrdStealSteal && (!strings.Contains(event.Message, "白百合") || !strings.Contains(event.Message, "9 金币")) {
			t.Fatalf("pick event missing the flower and its reference sale price: %s", event.Message)
		}
	}
	if op, ok := automation.PlanOneFriendTouch(r.state, friend, now); ok {
		t.Fatalf("exhausted eligible gardens but planned %+v", op)
	}
}

func TestFriendTouchReservesTwoAttemptsWhilePickingAnotherGarden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newOperationEventTestRunner()
		r.bus = NewBus()
		r.policy = automation.DefaultPolicy()
		friend := r.policy.Plant.FriendSteal
		friend.Enabled = true
		start := time.Now()
		r.state.ApplyV([]byte(fmt.Sprintf(`{
			"7":{"0":{"0":100}},
			"24":{"0":{"0":100,"9":%d},"1":[{"0":100,"1":2001},{"0":100,"1":2002}]},
			"28":{"5":[{"0":2001,"1":"甲","4":20},{"0":2002,"1":"乙","4":20}]},
			"110":{"1":{"2001":{"0":1},"2002":{"0":1}}},
			"111":{"0":{"0":100,"1":{"2001":8,"2002":9},"3":%d}}
		}`, start.UnixMilli(), start.UnixMilli())))
		gardenA := fmt.Sprintf(`{"10":{"0":23001,"1":3,"2":1},"11":{"0":23011,"1":2,"2":1,"5":%d},"12":{"0":23020,"1":2,"2":1,"5":%d}}`,
			start.Add(6*time.Second).UnixMilli(), start.Add(12*time.Second).UnixMilli())
		gardenB := `{"20":{"0":23001,"1":3,"2":1}}`
		for _, step := range []struct {
			after time.Duration
			kind  clientproto.RPCName
			uid   int64
			land  int32
			visit string
		}{
			{0, clientproto.RPCFrdHomeGetFrdHomeInfo, 2001, 0, gardenA},
			{0, clientproto.RPCFrdHomeGetFrdHomeInfo, 2002, 0, gardenB},
			{0, clientproto.RPCFrdStealSteal, 2002, 20, ""},
			{6 * time.Second, clientproto.RPCFrdHomeGetFrdHomeInfo, 2001, 0, gardenA},
			{0, clientproto.RPCFrdStealSteal, 2001, 11, ""},
			{6 * time.Second, clientproto.RPCFrdStealSteal, 2001, 12, ""},
		} {
			if step.after > 0 {
				if op, ok := automation.PlanOneFriendTouch(r.state, friend, time.Now()); ok {
					t.Fatalf("expected to wait for maturity, got %+v", op)
				}
				time.Sleep(step.after)
			}
			now := time.Now()
			op, ok := automation.PlanOneFriendTouch(r.state, friend, now)
			if !ok || op.Kind != step.kind.String() || op.TargetUID != step.uid || op.TargetID != step.land {
				t.Fatalf("wanted %s, friend %d, land %d at %s; got %+v", step.kind, step.uid, step.land, now.Sub(start), op)
			}
			used, _, observed, _ := r.state.FriendStealCounters(step.uid, now)
			if step.visit != "" {
				r.state.ApplyV([]byte(fmt.Sprintf(`{"133":{"0":{"0":%d,"1":%s}}}`, step.uid, step.visit)))
			}
			r.handleOperationSuccess(t.Context(), operationResult{
				operationAttempt: operationAttempt{op: &op, startedAt: now, friendStealUsedBefore: used, friendStealUsedBeforeSet: observed},
				finishedAt:       now,
			})
		}
		if op, ok := automation.PlanOneFriendTouch(r.state, friend, time.Now()); ok {
			t.Fatalf("both friends' quotas should be exhausted, got %+v", op)
		}
	})
}
