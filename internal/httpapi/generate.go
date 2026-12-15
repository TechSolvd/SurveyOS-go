// Package httpapi serves the employee browser and session endpoints.
package httpapi

//go:generate oapi-codegen -generate types,chi-server -package httpapi -o api.gen.go ../../api/openapi.yaml
