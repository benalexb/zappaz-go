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
}

// Changes is a checked body for Update. An empty field stays as it is.
type Changes struct {
	APIKey     string
	Model      string
	Translates bool
}

// ParseNew reads the strict body for a new connection.
func ParseNew(data map[string]any) (NewConnection, error) {
	trim(data)
	v := validate.New(data)
	v.Strict("provider", "apiKey", "model", "baseUrl")
	provider, _ := v.String("provider").Required().Enum(string(OpenRouter), string(OpenAI), string(Anthropic), string(Compatible)).Value()
	key, _ := v.String("apiKey").Required().Min(1).Max(maxKey).Pattern(visibleRE, visibleMessage).Value()
	model, _ := v.String("model").Required().Min(1).Max(maxModel).Pattern(visibleRE, visibleMessage).Value()
	in := NewConnection{Provider: Provider(provider), APIKey: key, Model: model}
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
	v.Strict("apiKey", "model", "translates")
	key, _ := v.String("apiKey").Optional().Min(1).Max(maxKey).Pattern(visibleRE, visibleMessage).Value()
	model, _ := v.String("model").Optional().Min(1).Max(maxModel).Pattern(visibleRE, visibleMessage).Value()
	translates, ok := v.Bool("translates").Optional().Value()
	if ok && !translates {
		v.Custom("translates", "Choose another connection instead")
	}
	if len(data) == 0 {
		v.Custom("", "Send at least one change")
	}
	return Changes{APIKey: key, Model: model, Translates: translates}, v.Err()
}

// languageRE is one line of text. A language is a tag such as pt-BR, or the words of the user.
var languageRE = regexp.MustCompile(`^[^\p{Cc}\p{Zl}\p{Zp}]*$`)

// SettingsChanges is a checked body for ChangeSettings.
type SettingsChanges struct {
	TranslateIncoming  *bool   // nil: stays as it is
	SetReadingLanguage bool    // false: stays as it is
	ReadingLanguage    *string // nil: the language of the interface
}

// ParseSettings reads the strict body for a change of the settings of a chat.
func ParseSettings(data map[string]any) (SettingsChanges, error) {
	v := validate.New(data)
	v.Strict("translateIncoming", "readingLanguage")
	var in SettingsChanges
	if on, ok := v.Bool("translateIncoming").Optional().Value(); ok {
		in.TranslateIncoming = &on
	}
	value, sent := data["readingLanguage"]
	in.SetReadingLanguage = sent
	if sent && value != nil {
		in.ReadingLanguage = new(parseLanguage(v, data, "readingLanguage"))
	}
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
	in := TranslateInput{Language: parseLanguage(v, data, "language")}
	if _, sent := data["messageIds"]; !sent {
		v.Array("messageIds").Required()
	}
	for i, id := range v.Strings("messageIds", 36, maxMessages) {
		if uuid.Validate(id) != nil {
			v.Custom(fmt.Sprintf("messageIds.%d", i), "Invalid UUID")
		}
		if !slices.Contains(in.MessageIDs, id) {
			in.MessageIDs = append(in.MessageIDs, id)
		}
	}
	return in, v.Err()
}

func parseLanguage(v *validate.V, data map[string]any, name string) string {
	if text, ok := data[name].(string); ok {
		data[name] = jsutil.Trim(text)
	}
	language, _ := v.String(name).Required().Min(1).Max(maxLanguage).Pattern(languageRE, "Use one line of text").Value()
	return language
}

func trim(data map[string]any) {
	for _, name := range []string{"apiKey", "model", "baseUrl"} {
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
