package webhooks

import "errors"

var (
	// API clients read the next two sentences in the validation issues, so they start with a capital.
	errSecret      = errors.New("Use visible ASCII characters, without spaces")                                  //nolint:staticcheck // ST1005
	errHeaderLimit = errors.New("At most 20 headers; transport and webhook secret headers cannot be overridden") //nolint:staticcheck // ST1005
	errHeaderName  = errors.New("invalid webhook header name")
	errHeaderValue = errors.New("invalid webhook header value")
	errEventBool   = errors.New("webhook event value must be boolean")
	errPage        = errors.New("invalid page")
	errPageSize    = errors.New("invalid page size")
)
