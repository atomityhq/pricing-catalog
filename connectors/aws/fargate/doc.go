// Package fargate implements the pricing-catalog connector for AWS Fargate.
//
// It ingests public, credential-free pricing data from:
//   - AWS Price List Bulk API offer file for Amazon ECS (Linux x86/ARM, Windows, ephemeral storage)
//   - AWS Price List Bulk API offer file for Amazon EKS (Linux x86, ephemeral storage)
//   - AWS Fargate Spot pricing JSON feed (ECS Linux x86/ARM Spot rates)
//
// See DESIGN.md for mapping decisions, assumptions, and known limitations.
package fargate
