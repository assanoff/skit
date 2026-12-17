// Package rest is a tiny typed-handler layer over net/http.
//
// A HandlerFunc returns a ResponseEncoder — a value that knows how to serialize itself
// — instead of writing to the ResponseWriter directly. This keeps response
// encoding and error handling in one place (Respond), makes handlers trivial to
// unit-test (assert on the returned value, not a recorded response), and lets a
// handler signal failure by returning an *errs.Error, which Respond maps to the
// right HTTP status. Mount these handlers with the router package.
//
// HandlerFunc implements http.Handler (via ServeHTTP, which runs the handler and
// calls Respond), so this typed application layer plugs into any net/http router
// with no adapter: it is the single boundary to the transport layer, and
// net/http middleware (func(http.Handler) http.Handler) always wraps it from the
// outside. See the router package for the two-layer model and the parallel
// Use/UseApp, With/WithApp, Handle/HandleApp method pairs.
//
// # ResponseEncoders and status
//
// A ResponseEncoder reports its body and content type; if it also implements an
// HTTPStatus() int method it sets the response status (otherwise 200, or 204 for
// a nil ResponseEncoder). JSON and JSONStatus wrap any value as a JSON ResponseEncoder, and
// *errs.Error is itself a ResponseEncoder, so a handler returns one uniform type for
// both success and failure.
//
// # Response envelopes
//
// Result, ResultItem and CursorResult share one shape — an "error_code" and a
// "data" object — so clients parse one structure across all endpoints:
//
//	list:   {"error_code":"ok","data":{"items":[...],"pagination":{"total_pages":..,"current_page":..,"limit":..,"total_items":..}}}
//	cursor: {"error_code":"ok","data":{"items":[...],"next":"..","prev":".."}}
//	single: {"error_code":"ok","data":{...}}
//
//	pg, err := page.Parse(q.Get("page"), q.Get("rows"))
//	if err != nil {
//		return errs.NewFieldError("page", err)
//	}
//	items, total, err := core.Query(ctx, pg)
//	return rest.NewResult(toDTOs(items), total, pg)
//
//	return rest.NewResultItem(toDTO(one))
//	return rest.NewCursorResult(toDTOs(items), next, "") // next from page.EncodeCursor
//
// To localize the items with the translation middleware, embed Result in a
// type that implements translation.TranslatableList over its Items.
//
// # Your own format of responses and errors
//
// The envelopes and the JSON of *errs.Error are defaults. A service whose
// clients expect another format, a public specification or one of its own,
// plugs it in from its own code:
//
//	what       implement                                connect
//	----       ---------                                -------
//	response   ResponseEncoder;                         return it from the handler
//	           HTTPStatus() int for a status not 200
//	request    Decoder; Validate() error to validate    rest.Decode(r, &in)
//	errors     ResponseEncoder over an *errs.Error;     first in router.New,
//	           a MidFunc that returns it instead        outside mid.Chain
//	404        the same encoder                         Router.NotFoundHandler
//
//	func formatErrors(next rest.HandlerFunc) rest.HandlerFunc {
//		return func(ctx context.Context, r *http.Request) rest.ResponseEncoder {
//			resp := next(ctx, r)
//			if e, ok := resp.(*errs.Error); ok {
//				return errorDoc{err: e} // your Encode and HTTPStatus
//			}
//			return resp
//		}
//	}
//
//	mids := append([]rest.MidFunc{formatErrors}, mid.Chain(cfg)...)
//	r := router.New(mids...)
//
// The errors middleware is the outermost one: mid.Chain (metrics, logging,
// hiding, translation) works with an *errs.Error and must see it first. An
// error that only needs a code or a status of its own needs no format: see
// errs.Policy and WithHTTPStatus. The encoder of the errors calls
// errs.Sanitize on the detail, as the Encode of *errs.Error does.
//
// These responses do not pass through a MidFunc and keep their own format: a
// rejection by the net/http middleware of auth (use its App twins, such as
// auth.AuthenticateApp), a 405 of the mux, an empty 500 of middleware.Panics,
// and the 500 Respond writes when Encode fails.
//
// The "OwnFormat" example of package router shows all of it at work.
//
// # Usage
//
//	func createWidget(ctx context.Context, r *http.Request) rest.ResponseEncoder {
//		var in CreateWidget
//		if err := rest.Decode(r, &in); err != nil {
//			return errs.From(err) // InvalidArgument -> 400
//		}
//		w, err := core.Create(ctx, in.Name)
//		if err != nil {
//			return errs.From(err) // the code of the core error, else Internal -> 500
//		}
//		return rest.JSONStatus(w, http.StatusCreated) // -> 201 application/json
//	}
//
//	// Compose cross-cutting behavior, outermost first:
//	h := rest.ChainMiddleware(createWidget, authMid, logMid)
//	resp := h(ctx, r)
//	_ = rest.Respond(ctx, w, resp)
//
// # API
//
//   - HandlerFunc: func(ctx, *http.Request) ResponseEncoder — the typed handler shape;
//     also an http.Handler (ServeHTTP), the boundary to the net/http layer.
//   - MidFunc / ChainMiddleware: wrap a HandlerFunc; mw[0] is the outermost
//     layer. ChainMiddleware returns a HandlerFunc, so a chained typed handler is
//     itself an http.Handler: mux.Handle(p, rest.ChainMiddleware(h, mids...)).
//   - Chain: collapse several MidFunc into one reusable MidFunc (same order; nil
//     elements skipped, so empty/all-nil is the identity). Use it to name a
//     bundle and pass it where a single MidFunc is expected; the []MidFunc + spread
//     form stays the primary way to accumulate middleware on a router group.
//   - Respond: write a ResponseEncoder to an http.ResponseWriter (nil -> 204; encode
//     failure -> 500 with a generic body; canceled ctx -> returns ctx.Err).
//   - JSON / JSONStatus: wrap a value as a JSON ResponseEncoder (status 200, or
//     explicit).
//   - Result / NewResult, ResultItem / NewResultItem, CursorResult /
//     NewCursorResult: the {error_code, data} envelopes of a page of a list
//     (offset), one object and a cursor page; NewPagination derives the offset
//     paging metadata, zero current_page and limit on an empty result.
//   - Decode: read a request body into a Decoder and run its Validate, if it
//     has one (validate.Check for struct tags), returning an *errs.Error
//     (InvalidArgument) on bad input.
//   - NoResponse: a ResponseEncoder telling Respond to write nothing (the handler
//     already wrote the response — redirect, stream, hijack).
//   - Param: read a path parameter (thin wrapper over http.Request.PathValue).
//
// To supervise the router as a server, wrap it with httpserver so it runs and
// drains under a worker.Group alongside the gRPC and status servers — REST has
// no server type of its own; it is just an http.Handler.
package rest
