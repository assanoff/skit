package errs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/matryer/is"
)

func TestFromContextErrors(t *testing.T) {
	is := is.New(t)

	// The client went away: not a server fault.
	canceled := From(fmt.Errorf("query: %w", context.Canceled))
	is.Equal(canceled.Code, Canceled)
	is.Equal(canceled.Message, "query: context canceled")
	is.True(!canceled.ServerFault())

	late := From(fmt.Errorf("query: %w", context.DeadlineExceeded))
	is.Equal(late.Code, DeadlineExceeded)
	is.True(late.ServerFault())

	// An explicit code wins over the cause.
	is.Equal(From(Wrapf(NotFound, context.Canceled, "load")).Code, NotFound)
}

func TestWithHTTPStatus(t *testing.T) {
	is := is.New(t)

	e := Newf(FailedPrecondition, "no money")
	is.Equal(e.HTTPStatus(), http.StatusBadRequest) // the table of codes
	is.Equal(e.WithHTTPStatus(http.StatusPaymentRequired).HTTPStatus(), http.StatusPaymentRequired)
	is.Equal(e.Code, FailedPrecondition)
}

func TestPolicyFrom(t *testing.T) {
	is := is.New(t)
	ctx := t.Context()
	errNoMoney := errors.New("no money")
	p := Policy{Convert: func(_ context.Context, err error) *Error {
		if errors.Is(err, errNoMoney) {
			return New(FailedPrecondition, err)
		}
		return nil
	}}

	// Convert gets the error as it was before a handler called From: a message
	// made of it does not name our functions and codes.
	for _, err := range []error{fmt.Errorf("pay: %w", errNoMoney), From(fmt.Errorf("pay: %w", errNoMoney))} {
		e := p.From(ctx, err)
		is.Equal(e.Code, FailedPrecondition)
		is.Equal(e.Message, "pay: no money")
	}
	// It leaves the others to From.
	is.Equal(p.From(ctx, Newf(NotFound, "x")).Code, NotFound)
	is.Equal(p.From(ctx, errors.New("boom")).Code, Internal)
	is.Equal(Policy{}.From(ctx, errors.New("boom")).Code, Internal)
	is.True(p.From(ctx, nil) == nil)
}

func TestPolicyPublic(t *testing.T) {
	is := is.New(t)
	ctx := t.Context()
	fault := Newf(Unavailable, "dial 10.0.0.5").
		WithTitle("db").WithMessageID("db.down").WithArgs(map[string]any{"host": "10.0.0.5"}).
		WithHTTPStatus(http.StatusBadGateway)

	// The code and the status stay, everything that tells the reason goes.
	hidden := Policy{}.Public(ctx, fault)
	is.Equal(hidden, &Error{
		Code: Unavailable, CodeStr: "unavailable", Message: "internal server error",
		httpStatus: http.StatusBadGateway,
	})
	is.Equal(fault.Message, "dial 10.0.0.5") // the error itself is left for the log

	is.Equal(Policy{ShowInternal: true}.Public(ctx, fault), fault)
	client := Newf(NotFound, "widget 7")
	is.Equal(Policy{}.Public(ctx, client), client)

	// Translate gets what the client may see.
	p := Policy{Translate: func(_ context.Context, e *Error) *Error {
		out := *e
		out.Message = "ru: " + e.Message
		return &out
	}}
	is.Equal(p.Public(ctx, fault).Message, "ru: internal server error")
	is.Equal(p.Public(ctx, client).Message, "ru: widget 7")
}
