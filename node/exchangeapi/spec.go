package exchangeapi

import _ "embed"

// OpenAPISpec contains the exchange integration contract shipped in every node binary.
//
//go:embed openapi.yaml
var OpenAPISpec []byte
