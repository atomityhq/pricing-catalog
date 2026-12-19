// Package gcpfilestore implements a pricing-catalog connector for Google Cloud
// Filestore (managed NFS file storage).
//
// SKUs are read from the Google Cloud Billing Catalog API v1 service
// services/D97E-AB26-5D95 (or a captured fixture reader) and normalized into
// canonical catalog.PricingRecord values. Fetch is the provider-specific
// fetch + normalization boundary; validation, ordering and snapshot
// construction stay in internal/pipeline.
package gcpfilestore
