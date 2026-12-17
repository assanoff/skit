// Package errs provides a single, transport-agnostic error type with stable
// codes, their HTTP statuses (grpcserver maps them to gRPC codes), errors of
// invalid input fields, and automatic redaction of secrets in user-facing
// messages. It depends on the standard library only.
//
// An *Error carries a machine-readable Code, an optional Title, a human
// Message (the "detail"), and optional Args used for i18n. It implements the
// standard error interface and unwraps to any underlying cause, so it composes
// with errors.Is/errors.As. The JSON shape is small and stable
// ({"code","title","detail","fields"}) so an *Error can be returned directly to
// API clients.
//
// # Codes
//
// Code is a stable classification whose integer values are aligned with
// google.golang.org/grpc/codes, so gRPC mapping is an identity and HTTP mapping
// is a small lookup table. Each code has a snake_case String (e.g.
// "invalid_argument") used as the wire "code" and as the default i18n key, and
// an HTTPStatus. ErrorType returns the same string, so otel.SetError writes it as
// the span's error.type. The canonical codes are OK, Canceled, Unknown,
// InvalidArgument, DeadlineExceeded, NotFound, AlreadyExists, PermissionDenied,
// ResourceExhausted, FailedPrecondition, Aborted, OutOfRange, Unimplemented,
// Internal, Unavailable, DataLoss, and Unauthenticated.
//
// # Creating errors
//
// New wraps an existing error, Newf formats a fresh message, and Wrapf wraps a
// cause behind a formatted prefix. The call site (function and file:line) is
// captured for logging. Chain WithTitle, WithMessageID, and WithArgs to enrich
// an error:
//
//	if w == nil {
//	    return errs.Newf(errs.NotFound, "widget %d not found", id).
//	        WithTitle("widget not found").
//	        WithMessageID("widget.not_found").
//	        WithArgs(map[string]any{"id": id})
//	}
//
//	// Wrap a low-level cause behind a stable code:
//	if err := db.QueryRow(...); err != nil {
//	    return errs.Wrapf(errs.Internal, err, "load widget %d", id)
//	}
//
// # Normalizing and inspecting
//
// From normalizes any error into an *Error (an error of a done context becomes
// Canceled or DeadlineExceeded, any other without a code Internal), and Is
// reports whether an error carries a given Code:
//
//	e := errs.From(err)                 // always an *errs.Error (or nil)
//	if errs.Is(err, errs.NotFound) {    // code-aware check
//	    ...
//	}
//
// # Policy: one set of rules for REST and gRPC
//
// A Policy is how a service answers with its errors, whatever the transport;
// mid.Config and grpcserver.Config take the same value. The zero Policy works:
// a server fault (HTTP status 5xx, ServerFault) is logged with its cause, and
// the client gets its code with the text "internal server error".
//
//	policy := errs.Policy{
//	    // An error of the service gets its code and status in one place.
//	    Convert: func(_ context.Context, err error) *errs.Error {
//	        if errors.Is(err, billing.ErrNoMoney) {
//	            return errs.New(errs.FailedPrecondition, err).
//	                WithHTTPStatus(http.StatusPaymentRequired).
//	                WithMessageID("billing.no_money")
//	        }
//	        return nil // not ours: From decides
//	    },
//	    Translate:    tr.ErrorFunc(i18n.LangFromContext), // nil — no translation
//	    ShowInternal: env != "production",                // default: hidden
//	}
//	router.New(mid.Chain(mid.Config{Errors: policy, Logger: log})...)
//	grpcserver.New(log, grpcserver.Config{Errors: policy})
//
// WithHTTPStatus is for a status the table of codes does not give, such as 402
// or 422. gRPC, and so a gateway in front of it, answers with the code.
//
// # Encoding (HTTP)
//
// Encode renders the error as JSON and returns (data, contentType, error),
// satisfying the web encoder contract. It runs the detail through Sanitize, so
// secrets never leak to clients. HTTPStatus gives the response status:
//
//	body, contentType, _ := e.Encode()
//	w.Header().Set("Content-Type", contentType)
//	w.WriteHeader(e.HTTPStatus())
//	w.Write(body)
//
// # Field errors
//
// FieldErrors collects the invalid fields of an input, so a client sees them
// all at once. Add skips a nil error; Err returns nil when nothing was added,
// else an InvalidArgument *Error whose Fields list the fields. NewFieldError
// builds the same error for one field. Every field error has the title "data
// validation error" and the detail "validation failed":
//
//	var fe errs.FieldErrors
//	id, err := uuid.Parse(q.Get("id"))
//	fe.Add("id", err)
//	from, err := time.Parse(time.DateOnly, q.Get("from"))
//	fe.Add("from", err)
//	if err := fe.Err(); err != nil {
//	    return err // 400: {"fields":[{"field":"id","error":"..."}, ...]}
//	}
//
// The package validate checks struct tags and reports through the same
// FieldErrors.
//
// # Sanitization
//
// Sanitize redacts common secret patterns (password/token/secret/api_key in
// key=value and JSON forms) and truncates to MaxMessageLen on a UTF-8 boundary.
// Encode applies it automatically; call it directly for any other string bound
// for logs or responses.
//
// # i18n
//
// An *Error is localized by the i18n package using MessageID (or, when unset,
// CodeStr) as the lookup key and Args as template data; Translator.ErrorFunc of
// that package is the Translate of a Policy. A hidden server fault has no
// MessageID, so its key is the code, such as "internal".
package errs
