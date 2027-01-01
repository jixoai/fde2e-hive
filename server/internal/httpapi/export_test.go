package httpapi

import "time"

// SetWebmailEventsRecheckInterval lowers the Webmail SSE credential recheck
// interval for tests in the external httpapi_test package. Tests must restore
// the returned previous value.
func SetWebmailEventsRecheckInterval(d time.Duration) time.Duration {
	prev := webmailEventsRecheckInterval
	webmailEventsRecheckInterval = d
	return prev
}
