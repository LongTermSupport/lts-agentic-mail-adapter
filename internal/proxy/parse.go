package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/textcheck"
)

// The contract fixes the shape of the check (a size bound before parsing,
// unknown keys refused, enums, lengths, charset) but not the fields or the
// numbers. These are the conservative choices made here: a short single-line
// summary, a closed kind, an optional closed suggested action, and a few
// short key/value facts. Every string is valid UTF-8 with no control,
// format (bidi, zero width, tag), line or paragraph separator, space
// separator other than U+0020, private-use or unassigned character, variation
// selector, invisible filler or replacement character (the one predicate in
// internal/textcheck, shared with the sanitiser), and is not blank; text is
// never normalised or trimmed.
const (
	// MaxRawBytes is the largest answer examined; bigger is refused unparsed.
	// The longest answer the limits below allow is under it when written without escapes,
	// as the reader seat's server writes it.
	MaxRawBytes = 16 * 1024
	// MaxSummaryRunes bounds the summary, which must also be non-empty.
	MaxSummaryRunes = 1000
	// MaxFacts bounds the number of facts. Fact keys must be distinct.
	MaxFacts = 8
	// MaxKeyLen bounds a fact key, which is 1 or more of a-z, 0-9 and underscore.
	MaxKeyLen = 32
	// MaxValueRunes bounds a fact value, which must be non-empty.
	MaxValueRunes = 200
)

// Kinds, a closed set.
const (
	KindQuestion = "question"
	KindRequest  = "request"
	KindNotice   = "notice"
	KindSpam     = "spam"
	KindOther    = "other"
)

// Suggested actions, a closed set. A suggestion is data, never an approval;
// the field may be absent, and an empty or null one is refused.
const (
	ActionAskHuman   = "ask_human"
	ActionDraftReply = "draft_reply"
	ActionIgnore     = "ignore"
)

// ErrSchema marks every refusal by Parse. The caller counts it; nothing is
// repaired or defaulted.
var ErrSchema = errors.New("proxy answer refused")

// ErrTooLarge is the size refusal, also an ErrSchema.
var ErrTooLarge = fmt.Errorf("%w: over the size bound", ErrSchema)

var (
	kinds   = map[string]bool{KindQuestion: true, KindRequest: true, KindNotice: true, KindSpam: true, KindOther: true}
	actions = map[string]bool{ActionAskHuman: true, ActionDraftReply: true, ActionIgnore: true}

	topKeys  = map[string]bool{"summary": true, "kind": true, "suggested_action": true, "facts": true}
	factKeys = map[string]bool{"key": true, "value": true}
)

// Fact is one extracted key and value, both untrusted text.
type Fact struct {
	Key   string
	Value string
}

// Result is a checked proxy answer. Every string in it is still untrusted
// text from outside.
type Result struct {
	Summary         string
	Kind            string
	SuggestedAction string
	Facts           []Fact
}

// Check holds a Result that Parse did not just make, one read back from a file another
// program writes, to the same limits.
func (r Result) Check() error {
	if err := checkText("summary", r.Summary, MaxSummaryRunes); err != nil {
		return err
	}
	if !kinds[r.Kind] || (r.SuggestedAction != "" && !actions[r.SuggestedAction]) {
		return refuse("kind or suggested_action is not in its closed set")
	}
	if len(r.Facts) > MaxFacts {
		return refuse("more than %d facts", MaxFacts)
	}
	keys := map[string]bool{}
	for _, f := range r.Facts {
		if keys[f.Key] {
			return refuse("a repeated fact key")
		}
		keys[f.Key] = true
		if err := errors.Join(checkKey(f.Key), checkText("fact value", f.Value, MaxValueRunes)); err != nil {
			return err
		}
	}
	return nil
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrSchema}, args...)...)
}

// Parse checks raw against the closed schema. It never panics and its errors
// never quote the input. An absent suggested_action means no action: the
// result's SuggestedAction is empty, and a caller must read that as "none",
// never as a default.
func Parse(raw []byte) (Result, error) {
	if len(raw) > MaxRawBytes {
		return Result{}, ErrTooLarge
	}
	if !utf8.Valid(raw) {
		return Result{}, refuse("not valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	res, err := readResult(dec)
	if err != nil {
		return Result{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Result{}, refuse("data after the object")
	}
	return res, nil
}

func readResult(dec *json.Decoder) (Result, error) {
	var res Result
	var summary, kind, action *string
	err := readObject(dec, topKeys, func(name string) error {
		switch name {
		case "summary":
			return readString(dec, &summary)
		case "kind":
			return readString(dec, &kind)
		case "suggested_action":
			return readString(dec, &action)
		}
		facts, err := readFacts(dec)
		res.Facts = facts
		return err
	})
	if err != nil {
		return Result{}, err
	}
	if err := res.fill(summary, kind, action); err != nil {
		return Result{}, err
	}
	return res, nil
}

func (r *Result) fill(summary, kind, action *string) error {
	if summary == nil || kind == nil || r.Facts == nil {
		return refuse("a required field is missing")
	}
	if err := checkText("summary", *summary, MaxSummaryRunes); err != nil {
		return err
	}
	if !kinds[*kind] {
		return refuse("kind is not in the closed set")
	}
	r.Summary, r.Kind = *summary, *kind
	if action != nil {
		if !actions[*action] {
			return refuse("suggested_action is not in the closed set")
		}
		r.SuggestedAction = *action
	}
	return nil
}

// readObject reads one JSON object, calling field for each key (already
// checked as exact, allowed and not repeated) to consume its value.
func readObject(dec *json.Decoder, allowed map[string]bool, field func(name string) error) error {
	if err := expectDelim(dec, '{'); err != nil {
		return err
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return refuse("malformed JSON")
		}
		name, ok := tok.(string)
		if !ok || !allowed[name] {
			return refuse("an unknown key")
		}
		if seen[name] {
			return refuse("a repeated key")
		}
		seen[name] = true
		if err := field(name); err != nil {
			return err
		}
	}
	return expectDelim(dec, '}')
}

func expectDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return refuse("malformed JSON")
	}
	if d, ok := tok.(json.Delim); !ok || d != want {
		return refuse("expected %q", rune(want))
	}
	return nil
}

// readString reads a value that must be a JSON string; null and every other
// type are refused (decoding null into a string would silently leave it empty).
func readString(dec *json.Decoder, dst **string) error {
	var s *string
	if err := dec.Decode(&s); err != nil || s == nil {
		return refuse("expected a string")
	}
	*dst = s
	return nil
}

func readFacts(dec *json.Decoder) ([]Fact, error) {
	if err := expectDelim(dec, '['); err != nil {
		return nil, err
	}
	facts := []Fact{}
	keys := map[string]bool{}
	for dec.More() {
		if len(facts) == MaxFacts {
			return nil, refuse("more than %d facts", MaxFacts)
		}
		f, err := readFact(dec)
		if err != nil {
			return nil, err
		}
		if keys[f.Key] {
			return nil, refuse("a repeated fact key")
		}
		keys[f.Key] = true
		facts = append(facts, f)
	}
	if err := expectDelim(dec, ']'); err != nil {
		return nil, err
	}
	return facts, nil
}

func readFact(dec *json.Decoder) (Fact, error) {
	var key, value *string
	err := readObject(dec, factKeys, func(name string) error {
		if name == "key" {
			return readString(dec, &key)
		}
		return readString(dec, &value)
	})
	if err != nil {
		return Fact{}, err
	}
	if key == nil || value == nil {
		return Fact{}, refuse("a fact needs a key and a value")
	}
	if err := checkKey(*key); err != nil {
		return Fact{}, err
	}
	if err := checkText("fact value", *value, MaxValueRunes); err != nil {
		return Fact{}, err
	}
	return Fact{Key: *key, Value: *value}, nil
}

func checkKey(k string) error {
	if len(k) < 1 || len(k) > MaxKeyLen {
		return refuse("a fact key length is out of bounds")
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return refuse("a fact key has a character outside a-z, 0-9 and underscore")
		}
	}
	return nil
}

// checkText holds s, which must not be empty, to maxRunes and the character rules.
func checkText(what, s string, maxRunes int) error {
	n := utf8.RuneCountInString(s)
	if n < 1 || n > maxRunes {
		return refuse("%s length is out of bounds", what)
	}
	if textcheck.HasHidden(s) {
		return refuse("%s holds a forbidden character", what)
	}
	if strings.TrimSpace(s) == "" || !textcheck.HasBase(s) {
		return refuse("%s is blank", what)
	}
	if textcheck.MarkRunLongerThan(s, textcheck.MaxAnswerMarkRun) {
		return refuse("%s holds more than %d combining marks in a row", what, textcheck.MaxAnswerMarkRun)
	}
	return nil
}
