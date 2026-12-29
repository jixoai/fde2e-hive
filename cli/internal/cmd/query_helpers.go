package cmd

import (
	"net/url"
)

// encodeQuery renders a small string map as a sorted URL query string.
func encodeQuery(values map[string]string) string {
	query := url.Values{}
	for key, value := range values {
		if value != "" {
			query.Set(key, value)
		}
	}
	return query.Encode()
}
