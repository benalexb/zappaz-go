// Package apperr is the application error type mirrored from the TypeScript AppError classes.
package apperr

import "net/http"

// Code is a stable machine-readable error identifier. The web UI translates errors by it.
type Code string

// Every code an HTTP or realtime response can carry, including /api/auth. The web catalogs
// translate this list, and a web test compares the two, so a new code needs its text there.
// Messages for each situation live at the call site, in English.
const (
	CodeInternalServerError       Code = "INTERNAL_SERVER_ERROR"
	CodeValidationError           Code = "VALIDATION_ERROR"
	CodeNotFound                  Code = "NOT_FOUND"
	CodeUnauthorized              Code = "UNAUTHORIZED"
	CodeForbidden                 Code = "FORBIDDEN"
	CodeConflict                  Code = "CONFLICT"
	CodeBadRequest                Code = "BAD_REQUEST"
	CodeRateLimited               Code = "RATE_LIMITED"
	CodeRouteNotFound             Code = "ROUTE_NOT_FOUND"
	CodeMediaUnavailable          Code = "MEDIA_UNAVAILABLE"
	CodePhoneNotResponding        Code = "PHONE_NOT_RESPONDING"
	CodeProfilePictureUnavailable Code = "PROFILE_PICTURE_UNAVAILABLE"
	CodeSessionNotConnected       Code = "SESSION_NOT_CONNECTED"
	CodeSessionNotEnabled         Code = "SESSION_NOT_ENABLED"
	CodeSessionLoggingOut         Code = "SESSION_LOGGING_OUT"
	CodeStorageUnavailable        Code = "STORAGE_UNAVAILABLE"
	CodeServerStarting            Code = "SERVER_STARTING"
	CodePayloadTooLarge           Code = "PAYLOAD_TOO_LARGE"
	CodeRequestTimeout            Code = "REQUEST_TIMEOUT"
	CodeUnsupportedMediaType      Code = "UNSUPPORTED_MEDIA_TYPE"
	CodeRangeNotSatisfiable       Code = "RANGE_NOT_SATISFIABLE"
	CodeAmbiguousMessageID        Code = "AMBIGUOUS_MESSAGE_ID"
	CodeContactIdentityConflict   Code = "CONTACT_IDENTITY_CONFLICT"
	CodeMessageNotEditable        Code = "MESSAGE_NOT_EDITABLE"
	CodeMessageEditFailed         Code = "MESSAGE_EDIT_FAILED"
	CodeRecipientNotOnWhatsApp    Code = "RECIPIENT_NOT_ON_WHATSAPP"
	CodeUntrustedOrigin           Code = "UNTRUSTED_ORIGIN"

	CodeSessionNotFound         Code = "SESSION_NOT_FOUND"
	CodeSessionAlreadyConnected Code = "SESSION_ALREADY_CONNECTED"
	CodeSessionLimitReached     Code = "SESSION_LIMIT_REACHED"
	CodeConversationNotFound    Code = "CONVERSATION_NOT_FOUND"
	CodeConversationEmpty       Code = "CONVERSATION_EMPTY"
	CodeMessageNotFound         Code = "MESSAGE_NOT_FOUND"
	CodeContactNotFound         Code = "CONTACT_NOT_FOUND"
	CodeContactPhoneTaken       Code = "CONTACT_PHONE_TAKEN"
	CodeLabelNotFound           Code = "LABEL_NOT_FOUND"
	CodeQuickMessageNotFound    Code = "QUICK_MESSAGE_NOT_FOUND"
	CodeQuickCommandTaken       Code = "QUICK_COMMAND_TAKEN"
	CodeSignatureNameRequired   Code = "SIGNATURE_NAME_REQUIRED"
	CodeWebhookNotFound         Code = "WEBHOOK_NOT_FOUND"
	CodeWebhookLogNotFound      Code = "WEBHOOK_LOG_NOT_FOUND"
	CodeWebhookLimitReached     Code = "WEBHOOK_LIMIT_REACHED"

	CodeLastAdmin               Code = "LAST_ADMIN"
	CodeSelfDelete              Code = "SELF_DELETE"
	CodeUserNotFound            Code = "USER_NOT_FOUND"
	CodeUserAlreadyExists       Code = "USER_ALREADY_EXISTS_USE_ANOTHER_EMAIL"
	CodeInvalidEmail            Code = "INVALID_EMAIL"
	CodeInvalidEmailOrPassword  Code = "INVALID_EMAIL_OR_PASSWORD"
	CodeInvalidPassword         Code = "INVALID_PASSWORD"
	CodeBannedUser              Code = "BANNED_USER"
	CodeKeyNotFound             Code = "KEY_NOT_FOUND"
	CodeOAuthAppUnknown         Code = "OAUTH_APP_UNKNOWN"
	CodeOAuthConnectionNotFound Code = "OAUTH_CONNECTION_NOT_FOUND"

	CodeAIConnectionNotFound     Code = "AI_CONNECTION_NOT_FOUND"
	CodeAIConnectionLimitReached Code = "AI_CONNECTION_LIMIT_REACHED"
	CodeAIKeyUnreadable          Code = "AI_KEY_UNREADABLE"
	CodeAIKeyRefused             Code = "AI_KEY_REFUSED"
	CodeAINoCredit               Code = "AI_NO_CREDIT"
	CodeAIModelNotFound          Code = "AI_MODEL_NOT_FOUND"
	CodeAIRequestRefused         Code = "AI_REQUEST_REFUSED"
	CodeAIRateLimited            Code = "AI_RATE_LIMITED"
	CodeAIBusy                   Code = "AI_BUSY"
	CodeAIUnavailable            Code = "AI_UNAVAILABLE"
	CodeAIAddressNotPermitted    Code = "AI_ADDRESS_NOT_PERMITTED"
	CodeAINotConnected           Code = "AI_NOT_CONNECTED"
	CodeAISignInExpired          Code = "AI_SIGN_IN_EXPIRED"
	CodeAITextTooLong            Code = "AI_TEXT_TOO_LONG"
	CodeAINoTranscription        Code = "AI_NO_TRANSCRIPTION"
	CodeAIAudioTooLong           Code = "AI_AUDIO_TOO_LONG"
)

// Issue is one zod-shaped validation problem.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
	Code    string `json:"code"`
}

// Error is a handled failure. Cause is logged and never serialized.
type Error struct {
	Status  int
	Code    Code
	Message string
	Issues  []Issue
	Cause   error
	Headers http.Header
}

// Error returns the user-facing message.
func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return string(e.Code)
}

// Unwrap returns the wrapped cause.
func (e *Error) Unwrap() error { return e.Cause }

// New builds an error for codes that have no dedicated constructor.
func New(status int, code Code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// BadRequest is 400 BAD_REQUEST. An empty message uses the TypeScript default.
func BadRequest(message string) *Error {
	if message == "" {
		message = "Invalid request"
	}
	return New(http.StatusBadRequest, CodeBadRequest, message)
}

// Validation is 400 VALIDATION_ERROR. An empty message uses the TypeScript default.
func Validation(message string) *Error {
	if message == "" {
		message = "Invalid data"
	}
	return New(http.StatusBadRequest, CodeValidationError, message)
}

// Unauthorized is 401 UNAUTHORIZED.
func Unauthorized(message string) *Error {
	if message == "" {
		message = "Unauthorized"
	}
	return New(http.StatusUnauthorized, CodeUnauthorized, message)
}

// Forbidden is 403 FORBIDDEN.
func Forbidden(message string) *Error {
	if message == "" {
		message = "Forbidden"
	}
	return New(http.StatusForbidden, CodeForbidden, message)
}

// NotFound is 404 NOT_FOUND.
func NotFound(message string) *Error {
	if message == "" {
		message = "Resource not found"
	}
	return New(http.StatusNotFound, CodeNotFound, message)
}

// Conflict is 409 CONFLICT.
func Conflict(message string) *Error {
	if message == "" {
		message = "Conflict"
	}
	return New(http.StatusConflict, CodeConflict, message)
}

// RateLimited is 429 RATE_LIMITED.
func RateLimited(message string) *Error {
	if message == "" {
		message = "Too many requests"
	}
	return New(http.StatusTooManyRequests, CodeRateLimited, message)
}

// RangeNotSatisfiable is 416 RANGE_NOT_SATISFIABLE and sets Content-Range.
func RangeNotSatisfiable(size int64) *Error {
	h := make(http.Header)
	h.Set("Content-Range", "bytes */"+itoa(size))
	return &Error{
		Status:  http.StatusRequestedRangeNotSatisfiable,
		Code:    CodeRangeNotSatisfiable,
		Message: "Invalid byte range",
		Headers: h,
	}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
