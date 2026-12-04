package webhooks

import (
	"regexp"
	"strconv"
)

var (
	pagePattern     = regexp.MustCompile(`^[1-9]\d{0,4}$`)
	pageSizePattern = regexp.MustCompile(`^[1-9]\d{0,2}$`)
)

// ParsePage echoes the accepted page string. A missing value is "1".
func ParsePage(raw string, present bool) (string, int, error) {
	if !present || raw == "" {
		return "1", 1, nil
	}
	return parseBounded(raw, pagePattern, 10000, errPage)
}

// ParsePageSize echoes the accepted page size. A missing value is "100".
func ParsePageSize(raw string, present bool) (string, int, error) {
	if !present || raw == "" {
		return "100", 100, nil
	}
	return parseBounded(raw, pageSizePattern, 100, errPageSize)
}

func parseBounded(raw string, pattern *regexp.Regexp, max int, fail error) (string, int, error) {
	if !pattern.MatchString(raw) {
		return "", 0, fail
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n > max {
		return "", 0, fail
	}
	return raw, n, nil
}
