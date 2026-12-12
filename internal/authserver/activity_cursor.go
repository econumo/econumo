package authserver

import (
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	activityCursorMax     = 1024
	activityCursorVersion = 1
)

// activityCursor is unsigned on purpose: every query stays scoped to the
// caller, so editing one can only change the editor's own paging. It holds
// positions and bindings only, and reaches SQL only as bound values.
type activityCursor struct {
	V int    `json:"v"`
	U string `json:"u"` // the viewer
	A string `json:"a"` // the appId parameter as sent, "" for none
	Z string `json:"z"` // the timezone name
	W string `json:"w"` // the watermark row id
	T string `json:"t"` // sort_at, UTC
	I string `json:"i"` // sort id
}

func cursorInvalid() error {
	return &errs.ValidationError{Msg: "This list changed. Load it again.", MsgCode: errs.CodeAuthServerActivityCursorInvalid}
}

func encodeActivityCursor(c activityCursor) string {
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeActivityCursor accepts only what encodeActivityCursor writes: Go's
// decoders also take case-folded keys, nulls, duplicates, whitespace and
// stray base64 bits, so the parsed cursor must encode back to the same bytes.
func decodeActivityCursor(s string) (activityCursor, bool) {
	var c activityCursor
	if len(s) > activityCursorMax {
		return c, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || json.Unmarshal(raw, &c) != nil || c.V != activityCursorVersion {
		return c, false
	}
	for _, id := range []string{c.U, c.W, c.I} {
		if p, err := vo.ParseId(id); err != nil || p.String() != id {
			return c, false
		}
	}
	// The layout's four-digit year admits 0000, which PostgreSQL's timestamp
	// refuses (there is no year 0); 0001-9999 is valid on both engines.
	if t, err := time.Parse(time.DateTime, c.T); err != nil || t.Year() < 1 || t.Format(time.DateTime) != c.T {
		return c, false
	}
	return c, encodeActivityCursor(c) == s
}
