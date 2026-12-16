package router_test

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/assanoff/skit/errs"
	"github.com/assanoff/skit/rest"
	"github.com/assanoff/skit/rest/mid"
	"github.com/assanoff/skit/rest/router"
	"github.com/assanoff/skit/validate"
)

// mediaType is the content type of the format.
const mediaType = "application/vnd.acme+json"

// widgetDoc is a widget in the format, both as a response and as a request
// body. Encode makes it a rest.ResponseEncoder and Decode a rest.Decoder;
// rest.Decode also runs Validate, which is optional. A library that builds the
// documents is called from the same methods.
type widgetDoc struct {
	Widget struct {
		ID   string `json:"id,omitempty"`
		Name string `json:"name" validate:"required"`
	} `json:"widget"`
}

func (d *widgetDoc) Encode() ([]byte, string, error) {
	data, err := json.Marshal(d)
	return data, mediaType, err
}

// HTTPStatus is optional: without it the status is 200.
func (d *widgetDoc) HTTPStatus() int { return http.StatusCreated }

func (d *widgetDoc) Decode(data []byte) error { return json.Unmarshal(data, d) }

func (d *widgetDoc) Validate() error { return validate.Check(d) }

// problem is one error of the format.
type problem struct {
	Reason string `json:"reason"`
	Text   string `json:"text"`
	Field  string `json:"field,omitempty"`
}

// errorDoc is an *errs.Error in the format.
type errorDoc struct{ err *errs.Error }

func (d errorDoc) HTTPStatus() int { return d.err.HTTPStatus() }

// Encode redacts the text itself: errs.Sanitize runs in the Encode of
// *errs.Error, which this one replaces.
func (d errorDoc) Encode() ([]byte, string, error) {
	var list []problem
	for _, f := range d.err.Fields {
		list = append(list, problem{
			Reason: d.err.CodeStr,
			Text:   errs.Sanitize(f.Error),
			Field:  f.Field,
		})
	}
	if len(list) == 0 {
		list = append(list, problem{
			Reason: d.err.CodeStr,
			Text:   errs.Sanitize(d.err.Message),
		})
	}

	data, err := json.Marshal(map[string][]problem{"problems": list})
	return data, mediaType, err
}

// formatErrors is a rest.MidFunc that puts every *errs.Error into the format.
func formatErrors(next rest.HandlerFunc) rest.HandlerFunc {
	return func(ctx context.Context, r *http.Request) rest.ResponseEncoder {
		resp := next(ctx, r)
		if e, ok := resp.(*errs.Error); ok {
			return errorDoc{err: e}
		}
		return resp
	}
}

// A service may answer in a format of its own or of a public specification:
// the DTOs implement rest.ResponseEncoder and rest.Decoder, and one middleware
// renders the errors. The handlers keep returning *errs.Error.
func Example_ownFormat() {
	create := func(_ context.Context, r *http.Request) rest.ResponseEncoder {
		var doc widgetDoc
		if err := rest.Decode(r, &doc); err != nil {
			return errs.From(err)
		}
		doc.Widget.ID = "42"
		return &doc
	}
	get := func(_ context.Context, r *http.Request) rest.ResponseEncoder {
		return errs.Newf(errs.NotFound, "widget %s not found", rest.Param(r, "id"))
	}
	noRoute := func(context.Context, *http.Request) rest.ResponseEncoder {
		return errs.Newf(errs.NotFound, "no such route")
	}

	// formatErrors is outermost: the standard chain inside it recognizes an
	// error by its type, *errs.Error.
	mids := append([]rest.MidFunc{formatErrors}, mid.Chain(mid.Config{MaskInternal: true})...)
	r := router.New(mids...)
	r.HandleApp("POST /widgets", create)
	r.HandleApp("GET /widgets/{id}", get)
	r.NotFoundHandler(rest.ChainMiddleware(noRoute, formatErrors).ServeHTTP)

	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodPost, "/widgets",
			strings.NewReader(`{"widget":{"name":"gadget"}}`)),
		httptest.NewRequest(http.MethodPost, "/widgets",
			strings.NewReader(`{"widget":{}}`)),
		httptest.NewRequest(http.MethodGet, "/widgets/7", nil),
		httptest.NewRequest(http.MethodGet, "/gadgets", nil),
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		fmt.Println(w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	// Output:
	// 201 application/vnd.acme+json {"widget":{"id":"42","name":"gadget"}}
	// 400 application/vnd.acme+json {"problems":[{"reason":"invalid_argument","text":"required","field":"widget.name"}]}
	// 404 application/vnd.acme+json {"problems":[{"reason":"not_found","text":"widget 7 not found"}]}
	// 404 application/vnd.acme+json {"problems":[{"reason":"not_found","text":"no such route"}]}
}
