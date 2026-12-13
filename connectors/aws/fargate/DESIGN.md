# AWS Fargate Pricing Connector

## Overview

This connector fetches and normalizes AWS Fargate
pricing into the existing canonical pricing model.

## Pricing Sources

- AWS pricing page:
  https://aws.amazon.com/fargate/pricing/
- On-Demand pricing:
  https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonECS/current/index.json
- Spot pricing:
  https://dftu77xade0tc.cloudfront.net/fargate-spot-prices.json

## Supported Pricing Dimensions

| Dimension | Billing Unit |
|---|---|
| vCPU | vCPU-hour |
| Memory | GB-hour |
| Ephemeral Storage | GB-hour |
| Windows License | vCPU-hour |

## Supported Purchase Models

- On-Demand
- Spot

## Supported Platforms

- Linux x86
- Linux ARM
- Windows x86

## Normalization Decisions

- Preserve AWS SKU identifiers and region codes.
- Map usage types to canonical pricing dimensions.
- Preserve currency and exact decimal prices.
- Preserve pricing tiers and effective dates where available.
- Normalize scientific notation without floating-point conversion.
- Sort and validate records using the existing catalog model.
- Return errors instead of silently producing partial results.

## Testing

- Unit tests passed.
- Connector contract tests passed.
- HTTP error handling tests passed.
- Full repository tests passed.
- Go vet passed.
- Statement coverage: 82.9%.

## Fixture Results

- On-Demand records: 8
- Spot records: 152
- Total records: 160

## Live Pricing Verification

Successfully tested on December 13, 2026.

- On-Demand records: 290
- Spot records: 152
- Total records: 442
- Total regions: 38

The HTTP timeout was increased to accommodate
large AWS pricing catalog responses.

## Assumptions and Limitations

- Linux and x86 are inferred for applicable usage types
  when explicit platform attributes are absent.
- Spot pricing supports Linux x86 and ARM.
- Spot identifiers are used to construct canonical SKUs.
- Spot effective dates are omitted when unavailable.
- Spot pricing may change over time.
- The Spot feed is not a guaranteed public API.
  Its metadata states that it is intended for use only
  on aws.amazon.com. Production use requires further review.
- Savings Plans and account-specific discounts are unsupported.
- Race testing was blocked by the local CGO configuration.

## AI Assistance

ChatGPT assisted with implementation guidance,
test development, debugging, and documentation.
