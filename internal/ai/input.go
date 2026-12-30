package ai

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/validate"
)

const (
	maxKey     = 512
	maxModel   = 200
	maxBaseURL = 500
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
