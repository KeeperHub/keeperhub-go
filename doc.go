// Package keeperhub is a Go client for the KeeperHub REST API.
//
// Create a Client with NewClient, then call the typed methods (ListProjects,
// CreateTag, GetFailureAlerts and so on) or DoJSON for any other endpoint.
//
// Errors fall into three classes: *APIError for a non-2xx response,
// *DecodeError for a 2xx response whose body cannot be decoded, and a wrapped
// transport error for everything else. IsNotFound, IsConflict and
// IsUnauthorized test for the common API errors.
package keeperhub
