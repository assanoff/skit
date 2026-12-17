// Package i18n is a thin wrapper over nicksnyder/go-i18n that loads message
// catalogs from an fs.FS (typically an embed.FS), resolves the request language
// from an Accept-Language header, and localizes *errs.Error messages by their
// MessageID/Code with Args as template data.
//
// Catalogs are JSON files named by BCP-47 tag, e.g. en.json, ru.json. Lookups
// fall back to the default language and then to the raw message id, so a missing
// translation degrades gracefully rather than erroring.
//
// # Usage
//
// Embed the catalogs, build a Translator with a default language, install the
// Middleware to resolve the request language, then localize errors per request:
//
//	//go:embed locales/*.json
//	var locales embed.FS
//
//	tr, err := i18n.New(locales, i18n.Config{
//	    DefaultLang: "en",
//	    Files:       []string{"locales/en.json", "locales/ru.json"},
//	})
//	if err != nil {
//	    return err
//	}
//
//	mux.Handle("/", tr.Middleware()(handler)) // sets request lang in context
//
//	// The errors of every response, REST and gRPC, in the language of the request:
//	policy := errs.Policy{Translate: tr.ErrorFunc(i18n.LangFromContext)}
//	router.New(mid.Chain(mid.Config{Errors: policy})...)
//
//	// Or one error by hand:
//	e := tr.TranslateError(i18n.LangFromContext(ctx), errs.From(err))
//
// TranslateError keys off e.MessageID (or e.CodeStr when unset) and feeds e.Args
// as template data; it returns a copy and never mutates the input. For plain
// strings use Localize / LocalizeData directly.
//
// # Language resolution
//
// Middleware stores the language the request asks for (RequestLang: the
// X-Language header, else the first Accept-Language tag, as a base code —
// "kk-KZ" reads "kk") via WithLang; LangFromContext reads it back downstream.
// The language is not limited to the catalogs: a lookup in a language without
// one falls back to DefaultLang, and the translation package maps it to its
// own languages. Match picks the best supported language for an
// Accept-Language value, DefaultLang when nothing matches. New always
// registers a localizer for the default language even if no catalog file
// declares it.
package i18n
