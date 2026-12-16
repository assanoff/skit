package orderapp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"

	"github.com/assanoff/skit/broker"
)

// Order is an order of the shop.
type Order struct {
	ID    string `json:"id"`
	Total int64  `json:"total"`
}

// payment is the data of the event payment.paid of the billing service.
type payment struct {
	OrderID string `json:"order_id"`
}

// App is the domain of the orders.
type App struct {
	log *slog.Logger
	pub broker.Publisher
}

// New builds the domain over pub; the assembly decides what stands behind it.
func New(log *slog.Logger, pub broker.Publisher) *App {
	return &App{log: log, pub: pub}
}

// Create announces the order: the event order.created goes to the topic
// orders with the order as its JSON data.
func (a *App) Create(ctx context.Context, o Order) error {
	data, err := json.Marshal(o, json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("orderapp: create: %w", err)
	}
	err = a.pub.Publish(ctx, broker.Message{
		Type:        "order.created",
		ContentType: "application/json",
		Data:        data,
		Topic:       "orders",
	})
	if err != nil {
		return fmt.Errorf("orderapp: create: %w", err)
	}
	return nil
}

// HandlePaid consumes the event payment.paid. A payment that names no order
// is given up on: delivered again, it would fail again. The consumer logs the
// error.
func (a *App) HandlePaid(ctx context.Context, m broker.Message) error {
	var p payment
	if err := json.Unmarshal(m.Data, &p); err != nil {
		return broker.Permanent(fmt.Errorf("orderapp: payment: %w", err))
	}
	if p.OrderID == "" {
		return broker.Permanent(errors.New("orderapp: a payment without an order"))
	}
	a.log.InfoContext(ctx, "order paid", "order_id", p.OrderID)
	return nil
}
