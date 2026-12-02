package tools

import (
	"context"
	"encoding/json"
)

// DetailSink collects UI details a tool records beside its text result.
// The model sees only the text. Callers that render a tool result read Raw.
type DetailSink struct {
	Raw json.RawMessage
}

type detailKey struct{}

// WithDetailSink returns ctx carrying sink. A nil sink leaves ctx unchanged.
func WithDetailSink(ctx context.Context, sink *DetailSink) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, detailKey{}, sink)
}

func detailSink(ctx context.Context) *DetailSink {
	if ctx == nil {
		return nil
	}
	sink, _ := ctx.Value(detailKey{}).(*DetailSink)
	return sink
}

func storeDetails(ctx context.Context, v any) {
	sink := detailSink(ctx)
	if sink == nil || v == nil {
		return
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	sink.Raw = raw
}
