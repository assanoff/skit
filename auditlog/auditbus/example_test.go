package auditbus_test

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/assanoff/skit/auditlog"
	"github.com/assanoff/skit/auditlog/auditbus"
	"github.com/assanoff/skit/auditlog/audittest"
	"github.com/assanoff/skit/broker"
	"github.com/assanoff/skit/eventbus"
)

// The producer publishes an Event on the bus and does not import auditlog;
// Register, wired once at startup, writes it through the recorder.
func Example() {
	ctx := context.Background()
	core := auditlog.NewCore(nil, audittest.NewStore())
	bus := eventbus.New(nil)
	auditbus.Register(bus, core)

	err := auditbus.Publish(ctx, bus, auditbus.Event{
		ModelType: "widget",
		ModelID:   "w-1",
		CreatedBy: "ann",
		Payload:   jsontext.Value(`{"name":"gear"}`),
	})
	fmt.Println("publish:", err)

	last, err := core.QueryLastByModelID(ctx, "widget", "w-1")
	fmt.Println(last.Version, last.CreatedBy, string(bytes.TrimSpace(last.Payload)), err)
	// Output:
	// publish: <nil>
	// 1 ann {"name":"gear"} <nil>
}

// Record serves a consumer of another bus: the handler decodes the message
// into an Event, and the error of the write decides the fate of the message.
func ExampleRecord() {
	core := auditlog.NewCore(nil, audittest.NewStore())
	handle := func(ctx context.Context, m broker.Message) error {
		var ev auditbus.Event
		if err := json.Unmarshal(m.Data, &ev); err != nil {
			return broker.Permanent(err) // it never decodes
		}
		err := auditbus.Record(ctx, core, ev)
		if errors.Is(err, auditlog.ErrInvalidPayload) {
			return broker.Permanent(err) // no retry makes it an object
		}
		return err // a later attempt may succeed
	}

	ctx := context.Background()
	for _, data := range []string{
		`{"model_type":"widget","model_id":"w-1","payload":{"name":"gear"}}`,
		`{"model_type":`,
		`{"model_type":"widget","model_id":"w-1","payload":["gear"]}`,
	} {
		err := handle(ctx, broker.Message{Data: []byte(data)})
		fmt.Println("recorded:", err == nil, "given up:", broker.IsPermanent(err))
	}

	last, err := core.QueryLastByModelID(ctx, "widget", "w-1")
	fmt.Println(last.Version, string(bytes.TrimSpace(last.Payload)), err)
	// Output:
	// recorded: true given up: false
	// recorded: false given up: true
	// recorded: false given up: true
	// 1 {"name":"gear"} <nil>
}
