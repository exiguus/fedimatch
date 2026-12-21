// Package api contains the wire types for the fedimatch HTTP API.
package api

// StatusResponse is returned by the GET /api/v1/status endpoint.
type StatusResponse struct {
	Status    string `json:"status"`
	Service   string `json:"service"`
	Timestamp string `json:"timestamp"`
}

// ErrorResponse is returned for failed requests.
type ErrorResponse struct {
	Status    int    `json:"status"`
	Error     string `json:"error"`
	Timestamp string `json:"timestamp"`
}
