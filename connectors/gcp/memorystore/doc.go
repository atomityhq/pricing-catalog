// Package gcpmemorystore implements a pricing-catalog connector for the
// Google Cloud Memorystore domain: managed in-memory data stores (Redis,
// Valkey and Memcached).
//
// SKUs are read from the Google Cloud Billing Catalog API v1 (or a captured
// fixture reader) and normalized into canonical catalog.PricingRecord values.
// Fetch is the provider-specific fetch + normalization boundary; validation,
// ordering and snapshot construction stay in internal/pipeline.
//
// The fetch, pagination, ordering and record-assembly plumbing in this package
// is complete. The provider-specific conversion functions in normalize.go are
// stubs that return ErrNotImplemented, so the package compiles and the
// scaffolding tests run while the pricing mapping is still unwritten.
package gcpmemorystore
