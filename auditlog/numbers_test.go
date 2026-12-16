package auditlog_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/matryer/is"

	"github.com/assanoff/skit/auditlog"
	"github.com/assanoff/skit/auditlog/audittest"
)

// Numbers are compared by their exact decimal value: a float64 rounds an
// integer above 2^53, and the change would be lost.
func TestCreateComparesNumbersExactly(t *testing.T) {
	tests := []struct {
		name          string
		first, second string
		stored        bool // the second snapshot is a new version
	}{
		{"int64 above 2^53", `{"id":9007199254740992}`, `{"id":9007199254740993}`, true},
		{"negative int64", `{"id":-9007199254740992}`, `{"id":-9007199254740993}`, true},
		{"longer than int64", `{"id":123456789012345678901234567890}`, `{"id":123456789012345678901234567891}`, true},
		{"decimal longer than float64", `{"sum":1234567890123456.781}`, `{"sum":1234567890123456.782}`, true},
		{"in an array of objects", `{"items":[{"id":9007199254740992}]}`, `{"items":[{"id":9007199254740993}]}`, true},
		{"small number", `{"n":1}`, `{"n":2}`, true},

		{"same int64", `{"id":9007199254740993}`, `{"id":9007199254740993}`, false},
		{"trailing zeros", `{"n":1.5}`, `{"n":1.500}`, false},
		{"exponent of a float64", `{"n":1e+21}`, `{"n":1000000000000000000000}`, false},
		{"exponent of a long number", `{"n":1.2345678901234567891e+21}`, `{"n":1234567890123456789100}`, false},
		{"zero", `{"n":0}`, `{"n":-0.0}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			is := is.New(t)
			core := auditlog.NewCore(nil, audittest.NewStore())
			create := func(payload string) auditlog.AuditLog {
				al, err := core.Create(t.Context(), auditlog.NewAuditLog{
					ModelType: "widget", ModelID: "1", Payload: jsontext.Value(payload),
				})
				is.NoErr(err)
				return al
			}

			is.Equal(create(tt.first).Version, 1)
			is.Equal(create(tt.second).Version != 0, tt.stored)
		})
	}
}

// The diffs show a change of a number a float64 rounds, with its exact values.
func TestDiffsShowExactNumbers(t *testing.T) {
	is := is.New(t)
	ctx := t.Context()
	core := auditlog.NewCore(nil, audittest.NewStore())
	for _, id := range []int64{9007199254740992, 9007199254740993, 9007199254740995} {
		_, err := core.Create(ctx, auditlog.NewAuditLog{
			ModelType: "widget", ModelID: "1", Payload: map[string]any{"owner_id": id, "price": 10},
		})
		is.NoErr(err)
	}

	var filter auditlog.QueryFilter
	filter.WithCurrentVersion(2)
	filter.WithTargetVersion(3)
	text, err := core.QueryDiffByModelID(ctx, "widget", "1", filter)
	is.NoErr(err)
	text = core.NormalizeDiff(text)
	is.True(strings.Contains(text, "9007199254740993")) // both values whole, not the digit that differs
	is.True(strings.Contains(text, "9007199254740995"))

	recs, err := core.QueryDiffAllVersionByModelID(ctx, "widget", "1")
	is.NoErr(err)
	is.Equal(len(recs), 3)
	is.Equal(len(recs[1].ChangedFields), 1) // price did not change
	body, err := json.Marshal(recs[1].ChangedFields[0])
	is.NoErr(err)
	is.Equal(string(body), `{"Key":"owner_id","OldValue":9007199254740992,"NewValue":9007199254740993}`)
}

// A number a float64 holds stays a float64 in the changed fields.
func TestChangedFieldsKeepFloat64(t *testing.T) {
	is := is.New(t)
	ctx := t.Context()
	core := auditlog.NewCore(nil, audittest.NewStore())
	for _, price := range []float64{10, 12.5} {
		_, err := core.Create(ctx, auditlog.NewAuditLog{
			ModelType: "widget", ModelID: "1", Payload: map[string]any{"price": price},
		})
		is.NoErr(err)
	}

	recs, err := core.QueryDiffAllVersionByModelID(ctx, "widget", "1")
	is.NoErr(err)
	is.Equal(len(recs), 2)
	is.Equal(recs[1].ChangedFields, []auditlog.Field{{Key: "price", OldValue: 10.0, NewValue: 12.5}})
}
