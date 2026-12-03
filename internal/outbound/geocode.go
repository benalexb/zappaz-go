package outbound

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/buildinfo"
	"github.com/benalexb/zappaz-go/internal/jsutil"
)

const (
	nominatimSearch = "https://nominatim.openstreetmap.org/search"
	geocodeMaxBody  = 1 << 20
)

// ErrNoResult means Nominatim returned an empty list.
var ErrNoResult = errNoResult{}

type errNoResult struct{}

func (errNoResult) Error() string { return "no geocode result" }

// Geocode looks up address with the shared production client.
func Geocode(ctx context.Context, address string) (float64, float64, error) {
	return defaultClient().Geocode(ctx, address)
}

// Geocode reads the first Nominatim hit for address.
// The request carries User-Agent zappaz/<version> and Accept-Language pt-BR, and no personal data.
func (c *Client) Geocode(ctx context.Context, address string) (float64, float64, error) {
	return c.geocode(ctx, nominatimSearch, address)
}

func (c *Client) geocode(ctx context.Context, endpoint, address string) (float64, float64, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return 0, 0, fmt.Errorf("geocode endpoint: %w", err)
	}
	query := u.Query()
	query.Set("format", "json")
	query.Set("q", strings.ReplaceAll(jsutil.Trim(address), ",", ""))
	u.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, 0, fmt.Errorf("geocode request: %w", err)
	}
	req.Header.Set("User-Agent", "zappaz/"+buildinfo.Version)
	req.Header.Set("Accept-Language", "pt-BR")

	resp, err := c.Do(ctx, req, geocodeMaxBody)
	if err != nil {
		return 0, 0, err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return 0, 0, fmt.Errorf("geocode status %d", resp.Status)
	}
	var rows []struct {
		Lat string `json:"lat"`
		Lon string `json:"lon"`
	}
	if err := json.Unmarshal(resp.Body, &rows); err != nil {
		return 0, 0, fmt.Errorf("geocode response: %w", err)
	}
	if len(rows) == 0 {
		return 0, 0, ErrNoResult
	}
	lat, err := strconv.ParseFloat(rows[0].Lat, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("geocode latitude: %w", err)
	}
	lon, err := strconv.ParseFloat(rows[0].Lon, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("geocode longitude: %w", err)
	}
	return lat, lon, nil
}
