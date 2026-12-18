package auditlog_test

import (
	"context"
	"errors"
	"testing"

	"github.com/assanoff/skit/auditlog"
	"github.com/assanoff/skit/auditlog/audittest"
	"github.com/assanoff/skit/auditlog/internal/mocks"
)

func TestCreateFirstVersion(t *testing.T) {
	var saved []auditlog.AuditLog
	store := &mocks.StoreMock{
		QueryLastByModelIDFunc: func(ctx context.Context, modelType string, modelID string) (auditlog.AuditLog, error) {
			return auditlog.AuditLog{}, auditlog.ErrNotFound
		},
		SaveFunc: func(ctx context.Context, al auditlog.AuditLog) error {
			saved = append(saved, al)
			return nil
		},
	}
	core := auditlog.NewCore(nil, store)

	got, err := core.Create(context.Background(), auditlog.NewAuditLog{
		ModelType: "widget", ModelID: "1", Method: "POST", Path: "/widgets",
		Payload: map[string]any{"name": "a"}, CreatedBy: "u1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 {
		t.Fatalf("version = %d, want 1", got.Version)
	}
	if len(saved) != 1 {
		t.Fatalf("save calls = %d, want 1", len(saved))
	}
	if saved[0].CreatedBy != "u1" || saved[0].ModelType != "widget" {
		t.Fatalf("saved entry mismatch: %+v", saved[0])
	}
}

func TestCreateSkipsUnchangedVersion(t *testing.T) {
	var saveCalls int
	store := &mocks.StoreMock{
		QueryLastByModelIDFunc: func(ctx context.Context, modelType string, modelID string) (auditlog.AuditLog, error) {
			return auditlog.AuditLog{Version: 1, Payload: []byte(`{"name":"a"}`)}, nil
		},
		SaveFunc: func(ctx context.Context, al auditlog.AuditLog) error {
			saveCalls++
			return nil
		},
	}
	core := auditlog.NewCore(nil, store)

	// Payload differs only in the normalized-away fields → treated as unchanged.
	got, err := core.Create(context.Background(), auditlog.NewAuditLog{
		ModelType: "widget", ModelID: "1",
		Payload: map[string]any{"name": "a", "updated_at": "2026-01-01T00:00:00Z", "updated_by": 7},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 0 {
		t.Fatalf("expected no new version, got %d", got.Version)
	}
	if saveCalls != 0 {
		t.Fatalf("save calls = %d, want 0 (unchanged)", saveCalls)
	}
}

func TestCreateBumpsVersionOnChange(t *testing.T) {
	var saved []auditlog.AuditLog
	store := &mocks.StoreMock{
		QueryLastByModelIDFunc: func(ctx context.Context, modelType string, modelID string) (auditlog.AuditLog, error) {
			return auditlog.AuditLog{Version: 1, Payload: []byte(`{"name":"a"}`)}, nil
		},
		SaveFunc: func(ctx context.Context, al auditlog.AuditLog) error {
			saved = append(saved, al)
			return nil
		},
	}
	core := auditlog.NewCore(nil, store)

	got, err := core.Create(context.Background(), auditlog.NewAuditLog{
		ModelType: "widget", ModelID: "1",
		Payload: map[string]any{"name": "b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 2 {
		t.Fatalf("version = %d, want 2", got.Version)
	}
	if len(saved) != 1 {
		t.Fatalf("save calls = %d, want 1", len(saved))
	}
}

// A payload that is not a JSON object or null is refused at its first write,
// not at the second one, which compares it with the first; nothing is stored.
func TestCreateRefusesNonObjectPayload(t *testing.T) {
	ctx := context.Background()
	store := audittest.NewStore()
	core := auditlog.NewCore(nil, store)

	for _, payload := range []any{[]int{1, 2}, "plain", 7, true} {
		got, err := core.Create(ctx, auditlog.NewAuditLog{ModelType: "list", ModelID: "1", Payload: payload})
		if !errors.Is(err, auditlog.ErrInvalidPayload) {
			t.Fatalf("payload %v: version %d, err %v; want ErrInvalidPayload", payload, got.Version, err)
		}
	}
	if _, err := store.QueryLastByModelID(ctx, "list", "1"); !errors.Is(err, auditlog.ErrNotFound) {
		t.Fatalf("a refused payload was stored: %v", err)
	}

	// An object and null, the snapshot of a deleted model, are written.
	for i, payload := range []any{map[string]any{"a": 1}, nil, map[string]any{"a": 2}} {
		got, err := core.Create(ctx, auditlog.NewAuditLog{ModelType: "widget", ModelID: "1", Payload: payload})
		if err != nil || got.Version != i+1 {
			t.Fatalf("payload %v: version %d, err %v; want version %d", payload, got.Version, err, i+1)
		}
	}
}
