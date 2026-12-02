package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SilkageNet/mygardenworld/internal/automation"
	"github.com/SilkageNet/mygardenworld/internal/babigame"
	"github.com/SilkageNet/mygardenworld/internal/babigame/clientproto"
	"github.com/SilkageNet/mygardenworld/internal/state"
)

func friendPurchaseSnapshot(at time.Time, bought int32) []byte {
	return []byte(fmt.Sprintf(`{"24":{"0":{"0":100,"9":%d,"104":{"2001":%d}},"1":[{"0":100,"1":2001}]}}`, at.UnixMilli(), bought))
}

func TestFriendPurchaseACKUsesOnlyItsCalendarDay(t *testing.T) {
	for _, tc := range []struct {
		name      string
		crosses   bool
		reply     int32 // -1 means empty ACK
		want      int32
		wantKnown bool
	}{
		{"same day empty ACK", false, -1, 5, true},
		{"same day delayed count", false, 4, 5, true},
		{"same day authoritative count", false, 6, 6, true},
		{"midnight server reports one", true, 1, 1, true},
		{"midnight server reports zero", true, 0, 0, true},
		{"midnight empty ACK", true, -1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			started := now
			if tc.crosses {
				started = now.Add(-24 * time.Hour)
			}
			r := newOperationEventTestRunner()
			r.state.ApplyV([]byte(`{"7":{"0":{"0":100}}}`))
			r.state.ApplyV(friendPurchaseSnapshot(started, 4))
			_, bought, _, observed := r.state.FriendStealCounters(2001, started)
			if !observed || bought != 4 {
				t.Fatalf("before purchase got %d, known=%v", bought, observed)
			}
			reply := []byte(`{}`)
			if tc.reply >= 0 {
				reply = friendPurchaseSnapshot(now, tc.reply)
			}
			r.state.ApplyV(reply)
			r.handleOperationSuccess(t.Context(), operationResult{
				operationAttempt: operationAttempt{
					op:        &automation.PlannedOp{Kind: clientproto.RPCFrdExtBuyStealCnt.String(), TargetUID: 2001, Count: 1},
					startedAt: started, friendStealBoughtBefore: bought, friendStealBoughtBeforeSet: observed,
				},
				finishedAt: now, raw: reply,
			})
			if _, got, _, known := r.state.FriendStealCounters(2001, now); got != tc.want || known != tc.wantKnown {
				t.Fatalf("after purchase got %d, known=%v; want %d, known=%v", got, known, tc.want, tc.wantKnown)
			}
		})
	}
}

func TestFriendPurchaseAcrossMidnightNeedsConfirmationAfterEmptyACK(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		midnight := state.NextCalendarDayReset(time.Now())
		time.Sleep(time.Until(midnight.Add(-time.Second)))
		started := time.Now()
		r := newOperationEventTestRunner()
		r.state.ApplyV([]byte(`{"7":{"0":{"0":100}}}`))
		r.state.ApplyV(friendPurchaseSnapshot(started, 4))
		r.state.ApplyV([]byte(fmt.Sprintf(`{"111":{"0":{"0":100,"1":{"2001":14},"3":%d}}}`, started.UnixMilli())))
		time.Sleep(time.Second)
		now := time.Now()
		r.state.ApplyV(friendPurchaseSnapshot(now, 0))
		result := operationResult{
			operationAttempt: operationAttempt{
				op:        &automation.PlannedOp{Kind: clientproto.RPCFrdExtBuyStealCnt.String(), TargetUID: 2001, Count: 1},
				startedAt: started, friendStealBoughtBefore: 4, friendStealBoughtBeforeSet: true,
			},
			finishedAt: now, raw: []byte(`{}`),
		}
		r.handleOperationSuccess(t.Context(), result)
		for _, raw := range [][]byte{
			nil, friendPurchaseSnapshot(started, 5),
			[]byte(`{"24":{"0":{"0":100,"104":{"2001":5}},"1":[]}}`),
			[]byte(fmt.Sprintf(`{"24":{"0":{"0":999,"9":%d,"104":{"2001":5}},"1":[]}}`, now.UnixMilli())),
			[]byte(fmt.Sprintf(`{"24":{"0":{"0":100,"9":%d,"104":[]},"1":[]}}`, now.UnixMilli())),
		} {
			r.state.ApplyV(raw)
			view := r.state.FriendTouch(now)
			if _, bought, _, known := r.state.FriendStealCounters(2001, now); bought != 0 || known || !view.PurchaseQuotaSyncPending || view.StealCntBuyObserved {
				t.Fatalf("purchase no longer fenced after %s: got %d, known=%v, pending=%v", raw, bought, known, view.PurchaseQuotaSyncPending)
			}
		}
		r.state.ApplyV(friendPurchaseSnapshot(now, 1))
		view := r.state.FriendTouch(now)
		if _, bought, _, known := r.state.FriendStealCounters(2001, now); !known || bought != 1 || view.PurchaseQuotaSyncPending {
			t.Fatalf("fresh snapshot must settle purchase: got %d, known=%v, pending=%v", bought, known, view.PurchaseQuotaSyncPending)
		}
	})
}

func TestQueuedFriendPickingRejectsFixedExclusionsBeforeSend(t *testing.T) {
	for _, friend := range []struct {
		uid  int64
		name string
	}{
		{75485026103424, "s3424.榴莲千层"},
		{49828537102482, "s2482.顾依萱"},
	} {
		for _, op := range []automation.PlannedOp{
			{Kind: clientproto.RPCFrdHomeGetFrdHomeInfo.String(), FeatureID: "plant.friend_steal"},
			{Kind: clientproto.RPCFrdHomeGetFrdHomeInfo.String(), FeatureID: "plant.friend_steal_elves"},
			{Kind: clientproto.RPCFrdStealSteal.String(), Action: "steal", Count: 1, TargetID: 11},
			{Kind: clientproto.RPCFrdStealSteal.String(), Action: "steal_elves", Count: 1, TargetID: 11, ItemID: 110132},
			{Kind: clientproto.RPCFrdExtBuyStealCnt.String(), Count: 1, ItemCost: map[int32]int32{1305: 1}},
		} {
			t.Run(friend.name+"/"+op.Kind+op.FeatureID+op.Action, func(t *testing.T) {
				r := newOperationEventTestRunner()
				op.TargetUID = friend.uid
				client := babigame.NewClient(&babigame.Session{})
				client.BeforeRPC = func(ctx context.Context, name string) error {
					if err := r.beforeGameRPC(ctx, name); err != nil {
						return err
					}
					return errors.New("unexpected send")
				}
				_, err := r.executePlannedOp(t.Context(), client, nil, &op)
				if err == nil || !strings.Contains(err.Error(), friend.name) {
					t.Fatalf("queued operation must be rejected by role UID, got %v", err)
				}
			})
		}
	}
}

func TestFriendTouchRechecksEntireGardenAfterPacing(t *testing.T) {
	for _, tc := range []struct {
		name       string
		stealsUsed int
		elfLand    int
		wantRPC    clientproto.RPCName
	}{
		{"pick ordinary flower", 0, 0, clientproto.RPCFrdStealSteal},
		{"elf appeared on target before pick", 0, 11, clientproto.RPCFrdStealSteal},
		{"elf appeared on another plot before pick", 0, 12, clientproto.RPCFrdStealSteal},
		{"buy for ordinary flower", 10, 0, clientproto.RPCFrdExtBuyStealCnt},
		{"elf appeared on another plot before purchase", 10, 12, clientproto.RPCFrdExtBuyStealCnt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newOperationEventTestRunner()
				r.policy = automation.DefaultPolicy()
				r.policy.AutomationEnabled = true
				friend := r.policy.Plant.FriendSteal
				friend.Enabled = true
				friend.AutoBuyTimes = true
				now := time.Now()
				r.state.ApplyV([]byte(fmt.Sprintf(`{
					"7":{"0":{"0":100,"32":{"1305":1}}},
					"24":{"0":{"0":100,"9":%d},"1":[{"0":100,"1":2001}]},
					"28":{"5":[{"0":2001,"1":"好友","4":20}]},
					"110":{"1":{"2001":{"0":1}}},
					"111":{"0":{"0":100,"1":{"2001":%d},"3":%d}},
					"133":{"0":{"0":2001,"1":{"11":{"0":23001,"1":3,"2":1},"12":{"0":23002,"1":1,"2":1}}}}
				}`, now.UnixMilli(), tc.stealsUsed, now.UnixMilli())))
				op, ok := automation.PlanOneFriendTouch(r.state, friend, now)
				if !ok || op.Kind != tc.wantRPC.String() {
					t.Fatalf("unexpected initial plan: %+v", op)
				}

				r.pacer = newRequestPacer(RequestPacing{})
				r.pacer.lastRequest = now
				client := babigame.NewClient(&babigame.Session{})
				readyToSend := errors.New("ready to send")
				client.BeforeRPC = func(ctx context.Context, name string) error {
					if err := r.beforeGameRPC(ctx, name); err != nil {
						return err
					}
					return readyToSend
				}
				done := make(chan error, 1)
				go func() {
					ctx := context.WithValue(t.Context(), scheduledOperationKey{}, true)
					_, err := r.executePlannedOp(ctx, client, nil, &op)
					done <- err
				}()
				synctest.Wait()
				switch tc.elfLand {
				case 11:
					r.state.ApplyV([]byte(`{"111":{"2":{"11":{"0":23001,"1":3,"2":1,"6":110132}}}}`))
				case 12:
					r.state.ApplyV([]byte(`{"111":{"2":{"12":{"0":23002,"1":1,"2":1,"6":110132}}}}`))
				}
				err := <-done
				wantSend := tc.elfLand == 0
				if err == nil || errors.Is(err, readyToSend) != wantSend {
					t.Fatalf("after pacing: %v, want send = %v", err, wantSend)
				}
				if got := r.state.FriendTouchSkipEnter(op.TargetUID, time.Now()); got != (tc.elfLand != 0) {
					t.Fatalf("unexpected friend visit cooldown after pacing: %v", got)
				}
			})
		})
	}
}

func TestFriendTouchRequestsMatchMiniClientFlow(t *testing.T) {
	verification, err := friendTouchVerificationArgs(&automation.PlannedOp{
		Kind: clientproto.RPCFrdStealEnterFrdSteal.String(),
	})
	if err != nil || jsonString(t, verification) != `{"point":[22,"\u003cdevice-fingerprint\u003e"]}` {
		t.Fatalf("verification=%s err=%v", jsonString(t, verification), err)
	}

	garden, err := friendTouchGardenRequest(&automation.PlannedOp{
		Kind:      clientproto.RPCFrdHomeGetFrdHomeInfo.String(),
		TargetUID: 2001,
	})
	if err != nil || jsonString(t, garden) != `{"frdUid":2001}` {
		t.Fatalf("garden=%s err=%v", jsonString(t, garden), err)
	}

	steal, err := friendTouchStealRequest(&automation.PlannedOp{
		Kind:      clientproto.RPCFrdStealSteal.String(),
		Action:    "steal",
		TargetUID: 2001,
		TargetID:  11,
		FlowerID:  23011,
		Count:     1,
	})
	if err != nil || jsonString(t, steal) != `{"frdUid":2001,"landId":11}` {
		t.Fatalf("steal=%s err=%v", jsonString(t, steal), err)
	}

	buy, err := friendTouchBuyRequest(&automation.PlannedOp{
		Kind: clientproto.RPCFrdExtBuyStealCnt.String(), TargetUID: 2001,
		TargetID: 11, FlowerID: 23011, Count: 1, ItemCost: map[int32]int32{1305: 1},
	})
	if err != nil || jsonString(t, buy) != `{"frdUid":2001,"buyCnt":1}` {
		t.Fatalf("buy=%s err=%v", jsonString(t, buy), err)
	}
}

func TestFriendTouchVerificationRejectsFriendTarget(t *testing.T) {
	op := &automation.PlannedOp{
		Kind:      clientproto.RPCFrdStealEnterFrdSteal.String(),
		TargetUID: 2001,
	}
	if _, err := friendTouchVerificationArgs(op); err == nil {
		t.Fatal("enterFrdSteal verification accepted a friend uid")
	}
}

func TestFriendTouchOperationRegistryUsesSeparateVerificationAndGardenRPCs(t *testing.T) {
	for _, rpc := range []clientproto.RPCName{
		clientproto.RPCFrdStealEnterFrdSteal,
		clientproto.RPCFrdHomeGetFrdHomeInfo,
		clientproto.RPCFrdStealSteal,
	} {
		spec, ok := operationSpecFor(rpc.String())
		if !ok || spec.args == nil || spec.run == nil {
			t.Fatalf("friend-touch RPC %s is not fully registered", rpc)
		}
	}
}
