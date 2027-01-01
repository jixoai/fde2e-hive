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

// SetModelsWSRecheckInterval lowers the models WS credential recheck interval
// for tests in the external httpapi_test package. Tests must restore the
// returned previous value.
func SetModelsWSRecheckInterval(d time.Duration) time.Duration {
	prev := modelsWSRecheckInterval
	modelsWSRecheckInterval = d
	return prev
}
