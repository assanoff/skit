package errs

import (
	"context"
	"net/http"
)

// hiddenMessage is what a client gets instead of the message of a server fault.
const hiddenMessage = "internal server error"

// Policy is how a service answers with its errors. The REST chain (rest/mid)
// and the gRPC server (grpcserver) take the same Policy, so an error has one
// code and one message over both. The zero Policy works: the codes of From, no
// translation, the messages of server faults hidden.
//
// Between From and Public the transport logs the error, so the log has what the
// client does not.
type Policy struct {
	// Convert turns an error of the service into an *Error: the code, the
	// message and, with WithHTTPStatus, the status of the answer. It finds its own
	// errors with errors.Is and errors.AsType, and returns nil for the others:
	// the function From takes them. An error a handler passed through the function
	// From comes here as it was before.
	Convert func(ctx context.Context, err error) *Error
	// Translate returns e in the language of the request, such as
	// Translator.ErrorFunc of package i18n does. It must not change e itself.
	// nil answers in the language the message is written in.
	Translate func(ctx context.Context, e *Error) *Error
	// ShowInternal sends the messages of server faults (HTTP status 5xx) to the
	// client, for development. By default the client gets "internal server
	// error" with the code of the error.
	ShowInternal bool
}

// From returns the *Error of err: of Convert or, when it returns nil, of the
// function From.
func (p Policy) From(ctx context.Context, err error) *Error {
	if err == nil {
		return nil
	}
	if p.Convert != nil {
		if e := p.Convert(ctx, underived(err)); e != nil {
			return e
		}
	}
	return From(err)
}

// underived returns the error the function From made err of, else err.
func underived(err error) error {
	if e, ok := err.(*Error); ok && e.derived { //nolint:errorlint // only an error that is one itself
		return e.wrapped
	}
	return err
}

// Public returns what the client gets of e: the message of a server fault is
// hidden, unless ShowInternal is set, and the result translated. e is not
// changed.
func (p Policy) Public(ctx context.Context, e *Error) *Error {
	if e.ServerFault() && !p.ShowInternal {
		e = &Error{Code: e.Code, CodeStr: e.CodeStr, Message: hiddenMessage, httpStatus: e.httpStatus}
	}
	if p.Translate == nil {
		return e
	}
	return p.Translate(ctx, e)
}

// ServerFault reports whether e is the fault of the server, HTTP status 5xx:
// such an error is logged, and its message is hidden from the client.
func (e *Error) ServerFault() bool {
	return e.HTTPStatus() >= http.StatusInternalServerError
}
