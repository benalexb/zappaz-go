package sessions

import (
	"context"
	"fmt"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
)

type historyItem struct {
	ID           string  `json:"id"`
	SessionID    string  `json:"sessionId"`
	RecipientJID string  `json:"recipientJid"`
	Type         *string `json:"type"`
	CreatedAt    string  `json:"createdAt"`
	UpdatedAt    string  `json:"updatedAt"`
}

type historyResponse struct {
	Total int                      `json:"total"`
	Data  map[string][]historyItem `json:"data"`
}

// History buckets send rows. A missing session is an empty result, matching the admin route.
func (s *Service) History(ctx context.Context, sessionID string, query map[string][]string, has func(string) bool) (historyResponse, error) {
	start, end, granularity, err := historyWindow(query, has)
	if err != nil {
		return historyResponse{}, err
	}
	rows, err := s.q().ListSendHistory(ctx, dbq.ListSendHistoryParams{
		SessionID: sessionID,
		StartAt:   time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC),
		EndAt:     time.Date(end.Year(), end.Month(), end.Day(), 23, 59, 59, int(time.Millisecond*999), time.UTC),
	})
	if err != nil {
		return historyResponse{}, err
	}
	out := historyResponse{Data: map[string][]historyItem{}}
	for _, row := range rows {
		key := historyBucket(row.CreatedAt, granularity)
		out.Data[key] = append(out.Data[key], historyItem{
			ID: row.ID, SessionID: row.SessionID, RecipientJID: row.RecipientJid, Type: row.Type,
			CreatedAt: row.CreatedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
			UpdatedAt: row.UpdatedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
		})
		out.Total++
	}
	return out, nil
}

func historyWindow(query map[string][]string, has func(string) bool) (time.Time, time.Time, string, error) {
	now := clock.Now().UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -30)
	end := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, int(time.Millisecond*999), time.UTC)
	granularity := "day"
	if has("startDate") {
		parsed, ok := parseISO(first(query["startDate"]))
		if !ok {
			return time.Time{}, time.Time{}, "", apperr.Validation("Start and end date must be valid ISO 8601 dates")
		}
		start = parsed
	}
	if has("endDate") {
		parsed, ok := parseISO(first(query["endDate"]))
		if !ok {
			return time.Time{}, time.Time{}, "", apperr.Validation("Start and end date must be valid ISO 8601 dates")
		}
		end = parsed
	}
	if has("granularity") {
		granularity = first(query["granularity"])
		if granularity != "day" && granularity != "week" && granularity != "month" {
			return time.Time{}, time.Time{}, "", apperr.Validation("Invalid request data")
		}
	}
	if !start.Before(end) {
		return time.Time{}, time.Time{}, "", apperr.BadRequest("Start date must be before end date")
	}
	return start, end, granularity, nil
}

func parseISO(value string) (time.Time, bool) {
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z07:00", "2006-01-02"}
	for _, layout := range layouts {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

// historyBucket uses the calendar year of the week's Monday, not the ISO week-year.
func historyBucket(t time.Time, granularity string) string {
	t = t.UTC()
	switch granularity {
	case "week":
		weekday := int(t.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		monday := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(weekday - 1))
		_, week := monday.ISOWeek()
		return fmt.Sprintf("%d-%d", week, monday.Year())
	case "month":
		return fmt.Sprintf("%d-%d", int(t.Month()), t.Year())
	default:
		return t.Format("2006-01-02")
	}
}
