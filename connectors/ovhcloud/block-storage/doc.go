// Package ovhcloudblockstorage implements the pricing-catalog connector for
// OVHcloud Public Cloud Block Storage: volumes (Classic, High Speed,
// High Speed Gen2, including LUKS-encrypted and multi-attach variants),
// volume snapshots and volume backups.
//
// The source is the public, unauthenticated OVHcloud order catalog
// (GET /order/catalog/public/cloud). See DESIGN.md for the pricing model and
// the mapping decisions.
package ovhcloudblockstorage
