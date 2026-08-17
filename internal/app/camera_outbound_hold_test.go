package app_test

import (
	"context"
	"testing"
	"time"

	"forestpatrol/internal/app"
	"forestpatrol/internal/domain"
	"forestpatrol/internal/persistence"
)

// singleCameraService builds a service whose station owns exactly one infrared
// camera, so two teams must compete for it.
func singleCameraService(t *testing.T) (*app.Service, *fakeClock) {
	t.Helper()
	fc := &fakeClock{t: time.Date(2026, 3, 15, 9, 0, 0, 0, time.UTC)}
	store := persistence.New(fc.now)
	store.Seed([]*domain.Equipment{
		{ID: "cam-1", Name: "Infrared Camera 1", Type: domain.EquipmentTypeInfraredCamera, Status: domain.EquipmentStatusInStock, Station: "hq"},
	}, []*domain.Vehicle{
		{ID: "veh-1", Name: "Supply Vehicle 1", Status: domain.VehicleStatusAvailable},
	})
	return app.NewService(store, fc.now, seqID()), fc
}

func submitCamera(t *testing.T, svc *app.Service, ctx context.Context, team string, urgency domain.Urgency) app.RequisitionView {
	t.Helper()
	r, err := svc.SubmitRequisition(ctx, app.SubmitRequisitionInput{
		TeamID: team, LeaderID: "leader-" + team, TargetStation: "north",
		EquipmentType: domain.EquipmentTypeInfraredCamera, Quantity: 1, Urgency: urgency,
	})
	if err != nil {
		t.Fatalf("submit %s: %v", team, err)
	}
	return r
}

func equipmentByID(t *testing.T, svc *app.Service, ctx context.Context, id string) app.EquipmentView {
	t.Helper()
	list, err := svc.ListEquipment(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("equipment %s not found", id)
	return app.EquipmentView{}
}

// TestCameraAlreadySignedOutIsNotTakenAway has one team sign the only infrared
// camera out of the warehouse and then lets a more urgent team request the same
// camera. Gear that already left the warehouse must stay with the team that
// signed for it; the newcomer waits in the queue. A camera that is merely
// allocated (not yet signed out) may still change hands by urgency.
func TestCameraAlreadySignedOutIsNotTakenAway(t *testing.T) {
	t.Run("signed out camera stays with its team", func(t *testing.T) {
		svc, fc := singleCameraService(t)
		ctx := context.Background()

		holder := submitCamera(t, svc, ctx, "team-a", domain.UrgencyRoutine)
		if _, err := svc.VerifyRequisition(ctx, holder.ID); err != nil {
			t.Fatal(err)
		}
		out, err := svc.RegisterOutbound(ctx, holder.ID, "leader-team-a")
		if err != nil {
			t.Fatalf("outbound: %v", err)
		}
		if out.EquipmentID != "cam-1" || out.Status != string(domain.StatusOutbound) {
			t.Fatalf("unexpected holder state %+v", out)
		}

		fc.advance(time.Minute)
		challenger := submitCamera(t, svc, ctx, "team-b", domain.UrgencyEmergency)
		got, err := svc.VerifyRequisition(ctx, challenger.ID)
		if err != nil {
			t.Fatalf("verify challenger: %v", err)
		}
		if got.Status != string(domain.StatusPending) {
			t.Fatalf("challenger status = %s, want pending (the camera already left the warehouse)", got.Status)
		}
		if got.EquipmentID != "" {
			t.Fatalf("challenger holds equipment %q, want none", got.EquipmentID)
		}

		stillHolder, _ := svc.GetRequisition(ctx, holder.ID)
		if stillHolder.Status != string(domain.StatusOutbound) || stillHolder.EquipmentID != "cam-1" {
			t.Fatalf("holder lost its camera: %+v", stillHolder)
		}
		cam := equipmentByID(t, svc, ctx, "cam-1")
		if cam.Status != string(domain.EquipmentStatusOutbound) || cam.AssignedTo != holder.ID {
			t.Fatalf("camera record = %+v, want outbound and assigned to %s", cam, holder.ID)
		}
	})

	t.Run("allocated camera can still change hands", func(t *testing.T) {
		svc, fc := singleCameraService(t)
		ctx := context.Background()

		holder := submitCamera(t, svc, ctx, "team-a", domain.UrgencyRoutine)
		if _, err := svc.VerifyRequisition(ctx, holder.ID); err != nil {
			t.Fatal(err)
		}
		fc.advance(time.Minute)
		challenger := submitCamera(t, svc, ctx, "team-b", domain.UrgencyEmergency)
		got, err := svc.VerifyRequisition(ctx, challenger.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != string(domain.StatusVerified) || got.EquipmentID != "cam-1" {
			t.Fatalf("emergency team should win an allocated-but-not-signed-out camera: %+v", got)
		}
		loser, _ := svc.GetRequisition(ctx, holder.ID)
		if loser.Status != string(domain.StatusPending) || loser.EquipmentID != "" {
			t.Fatalf("previous holder should be queued: %+v", loser)
		}
	})
}
