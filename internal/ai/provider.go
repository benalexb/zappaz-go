package ai

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/outbound"
)

// Provider is a kind of AI service.
type Provider string

// OpenRouter, OpenAI and Compatible speak the Chat Completions API of OpenAI. Anthropic has its own.
const (
	OpenRouter Provider = "openrouter"
	OpenAI     Provider = "openai"
	Anthropic  Provider = "anthropic"
	Compatible Provider = "compatible"
)

const (
	openRouterURL = "https://openrouter.ai/api/v1"
	openAIURL     = "https://api.openai.com/v1"
	anthropicURL  = "https://api.anthropic.com/v1/messages"

	anthropicVersion = "2026-10-21"
	// anthropicMaxTokens has to be sent. It includes what the model writes while it thinks.
	anthropicMaxTokens = 8192

	requestTimeout = time.Minute
	// maxRequestBytes has room for the longest recording of media.Speech, which is by far the largest request.
	maxRequestBytes = media.MaxSpeechBytes + 1<<20
	maxAnswerBytes  = 1 << 20
)

// Doer sends a request to a provider. Tests replace it.
type Doer interface {
	Do(ctx context.Context, req *http.Request, maxBody int64) (*outbound.Response, error)
}

var _ Doer = (*outbound.Client)(nil)

// NewClient returns the client for the providers. It reaches only public addresses, so a model on the local network
// does not work.
func NewClient() *outbound.Client { return outbound.New(clientOptions()) }

func clientOptions() outbound.Options {
	return outbound.Options{
		Timeout:         requestTimeout,
		HeaderTimeout:   requestTimeout,
		MaxRequestBytes: maxRequestBytes,
		Acquire: func(ctx context.Context) (func(), error) {
			release, ok := limits.AcquireAI(ctx)
			if !ok {
				return nil, apperr.RateLimited("Resource capacity exceeded; retry later")
			}
			return release, nil
		},
	}
}

// target is one model with the key for it.
type target struct {
	provider Provider
	baseURL  string
	key      string
	model    string
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// address is where the API of OpenAI and those like it begin.
func (t target) address() string {
	switch t.provider {
	case OpenRouter:
		return openRouterURL
	case OpenAI:
		return openAIURL
	default:
		return t.baseURL
	}
}

// complete asks the model and returns its whole answer. An answer that was cut off is an error.
func complete(ctx context.Context, doer Doer, to target, prompt string) (string, error) {
	req, err := newRequest(ctx, to, prompt)
	if err != nil {
		return "", err
	}
	answer, err := send(ctx, doer, req)
	if err != nil {
		return "", err
	}
	if to.provider == Anthropic {
		return readAnthropic(answer)
	}
	return readChat(answer)
}

func send(ctx context.Context, doer Doer, req *http.Request) ([]byte, error) {
	res, err := doer.Do(ctx, req, maxAnswerBytes)
	if err != nil {
		return nil, transportError(err)
	}
	if res.Status != http.StatusOK {
		return nil, providerError(res.Status, res.Body)
	}
	return res.Body, nil
}

func newRequest(ctx context.Context, to target, prompt string) (*http.Request, error) {
	messages := []chatMessage{{Role: "user", Content: prompt}}
	header := http.Header{"Content-Type": {"application/json"}}
	address := to.address() + "/chat/completions"
	body := map[string]any{"model": to.model, "messages": messages}
	switch to.provider {
	case Anthropic:
		address = anthropicURL
		header.Set("X-Api-Key", to.key)
		header.Set("Anthropic-Version", anthropicVersion)
		body["max_tokens"] = anthropicMaxTokens
	case OpenAI:
		// A project can be set to keep every request. These are the messages of other people.
		body["store"] = false
	case OpenRouter, Compatible:
	default:
		return nil, fmt.Errorf("unknown AI provider %q", to.provider)
	}
	if to.provider != Anthropic {
		header.Set("Authorization", "Bearer "+to.key)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode the request to the AI provider: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("request to the AI provider: %w", err)
	}
	req.Header = header
	return req, nil
}

func readChat(raw []byte) (string, error) {
	var answer struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
				Refusal string `json:"refusal"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return "", unusable("not a chat completion")
	}
	if len(answer.Error) > 0 && string(answer.Error) != "null" {
		// OpenRouter answers 200 as soon as a model takes the request, and tells a later failure in the body.
		return "", providerError(errorStatus(raw), raw)
	}
	if len(answer.Choices) == 0 {
		return "", unusable("no choices")
	}
	choice := answer.Choices[0]
	switch {
	case choice.Message.Refusal != "" || choice.FinishReason == "content_filter":
		return "", refused("the model refused")
	case choice.FinishReason == "length" || choice.FinishReason == "error":
		return "", unusable("finish reason " + choice.FinishReason)
	}
	return text(choice.Message.Content)
}

func readAnthropic(raw []byte) (string, error) {
	var answer struct {
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return "", unusable("not a message")
	}
	switch answer.StopReason {
	case "end_turn", "stop_sequence":
	case "refusal":
		return "", refused("the model refused")
	default:
		return "", unusable("stop reason " + word(answer.StopReason))
	}
	var out strings.Builder
	for _, block := range answer.Content {
		if block.Type == "text" { // a thinking block can come first
			out.WriteString(block.Text)
		}
	}
	return text(out.String())
}

func text(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", unusable("no text")
	}
	return s, nil
}

// failure is what a provider says about an error. The message can repeat the text that was sent, or a part of the key,
// so it is only compared and never shown or logged.
type failure struct {
	Type    string          `json:"type"`
	Code    json.RawMessage `json:"code"` // OpenAI sends text and OpenRouter a number
	Message string          `json:"message"`
	Details struct {
		ErrorCode string `json:"error_code"`
	} `json:"details"`
	Metadata struct {
		LimitSource string `json:"limit_source"` // OpenRouter: which budget is used up
	} `json:"metadata"`
}

// spent are the codes and types with which OpenAI and Anthropic say that the money is used up.
var spent = []string{
	"insufficient_quota", "credit_balance_exhausted", "organization_spend_limit_exceeded", "project_spend_limit_exceeded",
	"api_key_spend_limit_exceeded", "organization_usage_limit_exceeded",
	"billing_error", "enforced_spend_limit_reached", "contract_spend_limit_reached",
}

// noCredit also knows the two cases in which Anthropic answers a plain 400: a spending limit that the customer has set,
// also for a workspace, and prepaid credit that is used up. Only the message tells them from a wrong request.
func (f failure) noCredit() bool {
	return f.is(spent...) || f.Metadata.LimitSource != "" ||
		strings.HasPrefix(f.Message, "You have reached your specified ") || strings.HasPrefix(f.Message, "Your credit balance is too low")
}

func readFailure(raw []byte) failure {
	var body struct {
		Error json.RawMessage `json:"error"`
	}
	var out failure
	// Any server can be behind a compatible address. What does not fit is left empty, and the status decides.
	_ = json.Unmarshal(raw, &body)
	_ = json.Unmarshal(body.Error, &out)
	return out
}

func (f failure) code() string {
	var code string
	_ = json.Unmarshal(f.Code, &code)
	return code
}

// errorStatus is the status inside an answer that came with 200, or 502.
func errorStatus(raw []byte) int {
	var status int
	if json.Unmarshal(readFailure(raw).Code, &status) != nil || status < 400 || status > 599 {
		return http.StatusBadGateway
	}
	return status
}

func (f failure) is(names ...string) bool {
	for _, name := range names {
		if f.Type == name || f.code() == name || f.Details.ErrorCode == name {
			return true
		}
	}
	return false
}

// providerError never answers 401, which would mean that the login to Zappaz has ended.
func providerError(status int, raw []byte) error {
	said := readFailure(raw)
	out := unavailable()
	switch {
	case status == http.StatusPaymentRequired, said.noCredit():
		out = apperr.New(http.StatusBadRequest, apperr.CodeAINoCredit, "The account at the AI provider has no credit left or has reached its spending limit")
	case status == http.StatusUnauthorized:
		out = apperr.New(http.StatusBadRequest, apperr.CodeAIKeyRefused, "The AI provider does not accept this key")
	case status == http.StatusNotFound, said.is("model_not_found"):
		out = apperr.New(http.StatusBadRequest, apperr.CodeAIModelNotFound, "The AI provider does not know this model")
	case status == http.StatusTooManyRequests:
		out = apperr.New(http.StatusTooManyRequests, apperr.CodeAIRateLimited, "The AI provider limits the number of requests; retry later")
	case status == http.StatusBadRequest, status == http.StatusForbidden, status == http.StatusMethodNotAllowed,
		status == http.StatusRequestEntityTooLarge, status == http.StatusUnsupportedMediaType, status == http.StatusUnprocessableEntity:
		out = refused("")
	}
	out.Cause = fmt.Errorf("the AI provider answered %d %s %s %s", status, word(said.Type), word(said.code()), word(said.Details.ErrorCode))
	return out
}

func transportError(err error) error {
	if errors.Is(err, outbound.ErrNotPermitted) {
		return notPermitted(err)
	}
	var own *apperr.Error
	if errors.As(err, &own) { // no free slot
		return err
	}
	out := unavailable()
	out.Cause = err
	var network *net.OpError
	var name *net.DNSError
	var certificate *tls.CertificateVerificationError
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) && !errors.As(err, &network) && !errors.As(err, &name) && !errors.As(err, &certificate) {
		// net/http repeats what it cannot read, and the cause goes to the log.
		out.Cause = errors.New("the connection to the AI provider was cut or is not valid HTTP")
	}
	return out
}

func notPermitted(cause error) error {
	out := apperr.New(http.StatusBadRequest, apperr.CodeAIAddressNotPermitted, "The address of the AI provider is not public. A model on a local network does not work.")
	out.Cause = cause
	return out
}

func unavailable() *apperr.Error {
	return apperr.New(http.StatusBadGateway, apperr.CodeAIUnavailable, "The AI provider did not answer or gave no usable answer")
}

// errUnusable tells an answer that makes no sense from a provider that does not answer.
var errUnusable = errors.New("unusable answer of the AI provider")

func unusable(why string) error {
	out := unavailable()
	out.Cause = fmt.Errorf("%w: %s", errUnusable, why)
	return out
}

func refused(why string) *apperr.Error {
	out := apperr.New(http.StatusBadRequest, apperr.CodeAIRequestRefused, "The AI provider refused the request")
	if why != "" {
		out.Cause = errors.New("answer of the AI provider: " + why)
	}
	return out
}

var wordRE = regexp.MustCompile(`^[a-z_]{1,64}$`)

// word lets only a plain identifier from a provider into the log.
func word(s string) string {
	if !wordRE.MatchString(s) {
		return "-"
	}
	return s
}
