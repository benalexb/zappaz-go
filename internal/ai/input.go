package ai

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/google/uuid"
)

const (
	maxKey     = 512
	maxModel   = 200
	maxBaseURL = 500
	// maxLanguage is enough for "colloquial Portuguese from the southeast of Brazil".
	maxLanguage = 100
)

// visibleRE is what a header can carry as a key, and what the names of models consist of.
var visibleRE = regexp.MustCompile(`^[\x21-\x7e]*$`)

const visibleMessage = "Use only visible ASCII characters, without spaces"

// NewConnection is a checked body for Create.
type NewConnection struct {
	Provider Provider
	APIKey   string
	Model    string
	BaseURL  string // only for Compatible, without a slash at the end
	// TranscriptionModel is nil when the connection cannot be chosen for voice messages.
	TranscriptionModel *string
}

// Changes is a checked body for Update. An empty field stays as it is.
type Changes struct {
	APIKey     string
	Model      string
	Translates bool

	SetTranscriptionModel bool // false: stays as it is
	TranscriptionModel    *string
	Transcribes           bool
}

// ParseNew reads the strict body for a new connection.
func ParseNew(data map[string]any) (NewConnection, error) {
	trim(data)
	v := validate.New(data)
	v.Strict("provider", "apiKey", "model", "baseUrl", "transcriptionModel")
	provider, _ := v.String("provider").Required().Enum(string(OpenRouter), string(OpenAI), string(Anthropic), string(Compatible)).Value()
	key, _ := v.String("apiKey").Required().Min(1).Max(maxKey).Pattern(visibleRE, visibleMessage).Value()
	model, _ := v.String("model").Required().Min(1).Max(maxModel).Pattern(visibleRE, visibleMessage).Value()
	in := NewConnection{Provider: Provider(provider), APIKey: key, Model: model}
	in.TranscriptionModel, _ = parseTranscriptionModel(v, data)
	if in.Provider == Anthropic && in.TranscriptionModel != nil {
		v.Custom("transcriptionModel", "Anthropic has no models for transcription")
	}
	if in.Provider == Compatible {
		if raw, ok := v.String("baseUrl").Required().Max(maxBaseURL).Value(); ok {
			if in.BaseURL, ok = parseBaseURL(raw); !ok {
				v.Custom("baseUrl", "Enter an https address without a user name, query or fragment")
			}
		}
	} else if _, sent := data["baseUrl"]; sent && provider != "" {
		v.Custom("baseUrl", "Only a compatible provider has an address of its own")
	}
	return in, v.Err()
}

// ParseChanges reads the strict body for a change. The address cannot change, because the stored key would then go to
// another server.
func ParseChanges(data map[string]any) (Changes, error) {
	trim(data)
	v := validate.New(data)
	v.Strict("apiKey", "model", "translates", "transcriptionModel", "transcribes")
	key, _ := v.String("apiKey").Optional().Min(1).Max(maxKey).Pattern(visibleRE, visibleMessage).Value()
	model, _ := v.String("model").Optional().Min(1).Max(maxModel).Pattern(visibleRE, visibleMessage).Value()
	translates, ok := v.Bool("translates").Optional().Value()
	if ok && !translates {
		v.Custom("translates", "Choose another connection instead")
	}
	transcribes, ok := v.Bool("transcribes").Optional().Value()
	if ok && !transcribes {
		v.Custom("transcribes", "Choose another connection instead")
	}
	if len(data) == 0 {
		v.Custom("", "Send at least one change")
	}
	in := Changes{APIKey: key, Model: model, Translates: translates, Transcribes: transcribes}
	in.TranscriptionModel, in.SetTranscriptionModel = parseTranscriptionModel(v, data)
	return in, v.Err()
}

// parseTranscriptionModel also tells whether the body has the field.
func parseTranscriptionModel(v *validate.V, data map[string]any) (*string, bool) {
	value, sent := data["transcriptionModel"]
	if value == nil {
		return nil, sent
	}
	model, _ := v.String("transcriptionModel").Required().Min(1).Max(maxModel).Pattern(visibleRE, visibleMessage).Value()
	return &model, true
}

// languageRE is one line of text. A language is a tag such as pt-BR, or the words of the user.
var languageRE = regexp.MustCompile(`^[^\p{Cc}\p{Zl}\p{Zp}]*$`)

// SettingsChanges is a checked body for ChangeSettings.
type SettingsChanges struct {
	TranslateIncoming  *bool   // nil: stays as it is
	SetReadingLanguage bool    // false: stays as it is
	ReadingLanguage    *string // nil: the language of the interface
	TranslateOutgoing  *bool
	SetWritingLanguage bool
	WritingLanguage    *string // nil: not chosen
}

// ParseSettings reads the strict body for a change of the settings of a chat.
func ParseSettings(data map[string]any) (SettingsChanges, error) {
	v := validate.New(data)
	v.Strict("translateIncoming", "readingLanguage", "translateOutgoing", "writingLanguage")
	var in SettingsChanges
	if on, ok := v.Bool("translateIncoming").Optional().Value(); ok {
		in.TranslateIncoming = &on
	}
	if on, ok := v.Bool("translateOutgoing").Optional().Value(); ok {
		in.TranslateOutgoing = &on
	}
	in.ReadingLanguage, in.SetReadingLanguage = parseNullableLanguage(v, data, "readingLanguage")
	in.WritingLanguage, in.SetWritingLanguage = parseNullableLanguage(v, data, "writingLanguage")
	if len(data) == 0 {
		v.Custom("", "Send at least one change")
	}
	return in, v.Err()
}

// TranslateInput is a checked body for Translate.
type TranslateInput struct {
	Language   string
	MessageIDs []string // each one once
}

// ParseTranslate reads the strict body for a translation.
func ParseTranslate(data map[string]any) (TranslateInput, error) {
	v := validate.New(data)
	v.Strict("language", "messageIds")
	in := TranslateInput{Language: parseLanguage(v, data, "language"), MessageIDs: parseMessageIDs(v, data, maxMessages)}
	return in, v.Err()
}

func parseMessageIDs(v *validate.V, data map[string]any, most int) []string {
	if _, sent := data["messageIds"]; !sent {
		v.Array("messageIds").Required()
	}
	var ids []string
	for i, id := range v.Strings("messageIds", 36, most) {
		if uuid.Validate(id) != nil {
			v.Custom(fmt.Sprintf("messageIds.%d", i), "Invalid UUID")
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// DraftInput is a checked body for TranslateDraft.
type DraftInput struct{ Language, Text string }

// ParseDraft reads the strict body for the translation of a draft.
func ParseDraft(data map[string]any) (DraftInput, error) {
	v := validate.New(data)
	v.Strict("language", "text")
	in := DraftInput{Language: parseLanguage(v, data, "language"), Text: parseText(v, data)}
	return in, v.Err()
}

// ParseOriginal reads the strict body with what a user typed.
func ParseOriginal(data map[string]any) (string, error) {
	v := validate.New(data)
	v.Strict("text")
	text := parseText(v, data)
	return text, v.Err()
}

// ParseStored reads the strict body with the messages whose originals or transcripts the user wants.
func ParseStored(data map[string]any) ([]string, error) {
	v := validate.New(data)
	v.Strict("messageIds")
	ids := parseMessageIDs(v, data, maxStored)
	return ids, v.Err()
}

func parseText(v *validate.V, data map[string]any) string {
	text, ok := v.String("text").Required().Max(maxDraft).Value()
	if ok && jsutil.Trim(text) == "" {
		v.Custom("text", "Enter a text")
	}
	return text
}

// parseNullableLanguage also tells whether the body has the field.
func parseNullableLanguage(v *validate.V, data map[string]any, name string) (*string, bool) {
	value, sent := data[name]
	if value == nil {
		return nil, sent
	}
	return new(parseLanguage(v, data, name)), true
}

func parseLanguage(v *validate.V, data map[string]any, name string) string {
	if text, ok := data[name].(string); ok {
		data[name] = jsutil.Trim(text)
	}
	language, _ := v.String(name).Required().Min(1).Max(maxLanguage).Pattern(languageRE, "Use one line of text").Value()
	return language
}

func trim(data map[string]any) {
	for _, name := range []string{"apiKey", "model", "baseUrl", "transcriptionModel"} {
		if text, ok := data[name].(string); ok {
			data[name] = jsutil.Trim(text)
		}
	}
}

func parseBaseURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || !visibleRE.MatchString(raw) || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") {
		return "", false
	}
	return strings.TrimRight(u.String(), "/"), true
}
