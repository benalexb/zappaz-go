package webhooks

import "errors"

var (
	// The next two strings are the TypeScript messages, including the capital letter.
	errSecret      = errors.New("Use caracteres ASCII visíveis, sem espaços")                                    //nolint:staticcheck // ST1005
	errHeaderLimit = errors.New("At most 20 headers; transport and webhook secret headers cannot be overridden") //nolint:staticcheck // ST1005
	errHeaderName  = errors.New("invalid webhook header name")
	errHeaderValue = errors.New("invalid webhook header value")
	errEventBool   = errors.New("webhook event value must be boolean")
	errPage        = errors.New("invalid page")
	errPageSize    = errors.New("invalid page size")
)
