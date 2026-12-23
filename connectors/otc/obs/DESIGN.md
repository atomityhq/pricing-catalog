# Open Telekom Cloud Object Storage Service (OBS) connector

This connector reads the public Open Telekom Cloud (OTC) price API for Object
Storage Service (OBS) and converts it into canonical `PricingRecord`s.
OTC now markets the platform as T Cloud Public.

Package: `connectors/otc/obs`. Connector name: `otc-obs`.

## Source

OTC publishes prices through its Price Calculator API. It needs no login or
API key.

| Service | Storage class | Address |
|---|---|---|
| `obs` | Standard | `https://calculator.otc-service.com/en/open-telekom-price-api/?serviceName=obs` |
| `woss` | Warm | `https://calculator.otc-service.com/en/open-telekom-price-api/?serviceName=woss` |
| `coss` | Cold | `https://calculator.otc-service.com/en/open-telekom-price-api/?serviceName=coss` |

Reference documentation: <https://docs.otc.t-systems.com/price-calculator/pc-api-ref.pdf>

Each response is JSON. The price items are under `response.result.<service>`.
The `response.stats` block reports `count`, `recordsCount`, `maxPages` and
`currentPage`. At the time of writing the three services returned 54 (obs),
43 (woss) and 59 (coss) items, each on a single page (`recordsPerPage` is 500).

The connector keeps the real API address in `Source.URL` for every record,
including when tests use a local test server. `Source.Type` is `api`.

## Pricing model

OBS is billed pay-as-you-go. OTC publishes three storage classes: Standard,
Warm and Cold. Prices exist for three regions: `eu-de`, `eu-nl` and `eu-ch2`.
Not every item exists in every region.

Price families found in the API:

- **Storage**: a monthly price per GB, in tiers by stored volume.
- **Requests**: flat prices. Standard, Warm and Cold each have their own.
- **Transition requests**: Warm and Cold.
- **Outbound traffic to the internet**: tiered by volume. The same tier table
  is published under all three services.
- **Other traffic**: inbound, internal, and cross-region traffic.
- **Early deletion fees**: Warm and Cold.
- **Restore charges**: Warm restore volume, and Cold restore requests and
  restore volume at standard, expedited and bulk speed.
- Cold "direct access" and "object storage buffer" items.

All prices are in EUR.

### Official service-description details

The official service description (section 6.4.1, page 93) lists these OBS
storage tiers, in EUR per GiB/month:

| Storage class | 0–5 GiB | 6–1,000 GiB | 1,001–50,000 GiB | 50,001–500,000 GiB | Above 500,000 GiB |
|---|---:|---:|---:|---:|---:|
| Standard, EU-DE | 0.000000 | 0.024200 | 0.023980 | 0.023650 | 0.023100 |
| Warm, EU-DE | 0.013200 | 0.012650 | 0.012320 | 0.012100 | 0.011550 |
| Cold, EU-DE | 0.004620 | 0.004620 | 0.004510 | 0.004400 | 0.004290 |

The same table lists request prices per 1,000: Standard €0.004730, Warm
€0.007700 and Cold €0.056100 (EU-DE). Standard outbound transfer has a
0–1 GiB free tier; later tiers are graduated and decrease from €0.074489
per GiB (2–1,000 GiB) to €0.041800 per GiB (above 5,000,000 GiB).

The service description specifies a 30-day minimum storage period for Warm
and 90 days for Cold. Early deletion/movement before the minimum period ends
can incur an early deletion fee. The official description does not list a
separate transition-request price line.

## Field mapping

One API price item becomes one `PricingRecord`.

| API field | `PricingRecord` field | Notes |
|---|---|---|
| (constant) | `Provider` | `otc` |
| (constant) | `Product` | `Object Storage Service` |
| `id` | `SKU`, `ProviderSKUID` | Unique per item. The region and tier number are part of the id. |
| `productId` | `ProviderProductID` | |
| `region` | `Region` | Used as given (`eu-de`, `eu-nl`, `eu-ch2`). |
| (constant) | `PurchaseModel` | `on_demand` |
| classification table | `BillingUnit`, `PricingDimension` | See Classification. |
| service name | `Dimensions["storage_class"]` | `standard`, `warm` or `cold`. |
| `priceAmount` | `Price.Amount`, `Price.Currency` | The text `0.012650 EUR` is split. The amount stays a decimal string. The currency must equal the item's `currency` field. |
| `fromOn`, `upTo` | `Tier` | See Tiers. |
| other fields | `Attributes` | `product_name`, `source_unit`, `id_group`, `from_on`, `up_to`. |

Prices are never converted to floating point numbers.

## Tiers

OTC publishes tiers as inclusive whole-number ranges, for example `0-5`,
`6-1000`, `1001-50000`. The connector copies them without changing them:
`Tier.StartQuantity` is `fromOn` and `Tier.EndQuantity` is `upTo`.

Only items that belong to a tiered group (non-empty `idGroupTiered`) get a
`Tier`. Single prices such as requests have no tier. The last tier of a group
uses a very large `upTo` value (`999999999999` or more). The connector treats
any value at or above `999999999999` as "no upper limit" and leaves
`EndQuantity` empty.

Because the boundaries are inclusive whole numbers, there is no unit between
`5` and `6`. Consumers should read the ranges as OTC publishes them.

## Classification

The connector uses an explicit table (`kinds` in `normalize.go`) keyed by the
item's `idGroupTiered`, or by `_idGroup` for items that are not tiered. Region
suffixes are not part of the key, so one entry covers all regions.

| Group | `pricing_dimension` | `billing_unit` | Extra `Dimensions` |
|---|---|---|---|
| Storage (`..._SP`) | `storage` | `GB-month` | `component=object_storage_buffer` for the Cold buffer item |
| Requests (`..._REQ`) | `requests` | `1000-requests` | |
| Transition requests (`..._TR`) | `requests` | `1000-requests` | `request_type=transition` |
| Early deletion (`..._ELDEL`) | `early_deletion` | `GB-month` | |
| Internet outbound (`OTC_OBST_OUTB`) | `data_transfer` | `GB` | `direction=out`, `traffic_scope=internet` |
| Inbound, internal, cross-region traffic | `data_transfer` | `GB` | `direction`, `traffic_scope` |
| Restore request (Cold) | `retrieval` | `1000-requests` | `retrieval_type=restore_request`, `restore_speed` |
| Restore volume (Warm and Cold) | `retrieval` | `GB` | `retrieval_type=restore_volume`, `restore_speed` |
| Cold direct access | `retrieval` | `GB-month` | `retrieval_type=direct_access` |

An item whose group is not in the table makes the connector fail with an
error. A new OTC price item therefore cannot be silently skipped or
misclassified.

## Official pricing rules and assumptions

The primary official reference checked for this connector is *T Cloud Public
Service Specifications & Additional Terms and Conditions*, revised
18 November 2026 (see Sources). The relevant sections are **6.1 (Method for
calculating charges, page 47)**, **6.1.2 (Storage, page 48)** and **6.4.1
(Object Storage Service, page 93)**.

1. **Monthly average and hourly proration.** Storage charges use average
   consumption during the calendar month. For usage shorter than a calendar
   month, the service quantity is multiplied by the hours used and divided by
   the total hours in that calendar month. The document states that storage
   is billed in GiB and that GB and GiB are used interchangeably in the
   document and on the bill.
2. **Graduated storage tiers.** OBS uses cumulative graduated pricing: fill
   each storage tier from the lowest upward, and price the quantity in each
   tier at that tier's rate. The official Standard, Warm and Cold tables have
   separate rates. Standard has a free 0–5 GiB tier; Warm and Cold have
   non-zero prices in their 0–5 tiers.
3. **Request units.** In the official price table (p. 93) the request rows
   are named "OBS Standard Requests per 1000", "OBS Warm Requests per 1000"
   and "OBS Cold Requests per 1000", and their charging-unit column reads
   "Piece". The connector therefore reads the price as per 1000 requests and
   uses the `1000-requests` billing unit for all three request groups. The
   API's Warm and Cold source unit (`Request`) is less explicit; it is kept
   unchanged in `Attributes["source_unit"]`.
4. **Transition requests.** The official service description's OBS price
   table does not show a separate transition-request line item. The API
   group names identify transition requests, but the official service
   description does not independently confirm their unit. The current
   `1000-requests` mapping is therefore an API-based interpretation and
   should be treated as unverified against this document.
5. **Restore units.** The official price table names the three Cold restore
   request rows (standard, bulk and expedited) "per 1000", with the charging
   unit "Piece", so restore requests map to `1000-requests`. The restore
   volume rows (Warm, and Cold at standard, bulk and expedited speed) list
   the unit "GiB/month". The same "GiB/month" label is used for traffic
   volume rows, so the connector treats it as a volume measured over the
   billing month and uses `GB` for restore volume and traffic. This is an
   interpretation of the label. The API's own unit for these items is
   `Restore`, which is kept in `Attributes["source_unit"]`.
6. **Early deletion.** The official price table lists Warm and Cold early
   deletion fees per GiB/month. The service description states minimum
   storage periods of 30 days for Warm and 90 days for Cold. Deleting or
   moving data before the applicable minimum period ends incurs an early
   deletion fee based on the shortfall and file size.
7. **Traffic.** The official price table lists one outbound table, named
   "OBS Standard Data Transfer Outbound" (unit GiB/month), with a free 0–1
   GiB tier and graduated tiers from 0.074489 to 0.041800 per GiB. Cross
   Region Traffic is listed at 0.000000 inbound and 0.022000 outbound, and
   "Standard Data Transfer Inbound Int" at 0.000000. Warm and Cold inbound
   are listed as not applicable. The service description says outgoing
   traffic is chargeable. Other traffic items in the API are mapped from
   their API names and values.
8. **Raw source units.** The connector preserves the API's original unit in
   `Attributes["source_unit"]`; normalization does not overwrite that
   evidence.
9. **VAT.** Section 6.1 (page 47) of the service description states that all
   prices exclude the taxes and duties applicable at the time of delivery.
   The prices are therefore net amounts. The connector stores them as given
   and has no tax field.

## Limitations and implementation notes

- The service description says storage is billed in GiB and explicitly says
  GB and GiB are used interchangeably in that document and on the bill. The
  API connector preserves the API's `GB` wording in `BillingUnit`; it does
  not perform a byte conversion. Consumers should be aware of this
  terminology difference.
- The Reserved price columns (`R12`, `R24`, `R36`, `RU12`, `RU24`, `RU36`)
  are not mapped. The connector is currently designed around the on-demand
  OBS API records; the reserved columns observed in the inspected API data
  were zero.
- The canonical model has no field for minimum storage duration. Warm's
  30-day and Cold's 90-day minimum periods are documented above but are not
  represented as structured fields in `PricingRecord`.
- The service description confirms the graduated storage model, request
  prices, early-deletion prices, restore prices, the Cold object storage
  buffer, cross-region traffic and the outbound-transfer tiers.
- These API items were not found in the price table text checked on p. 93:
  transition requests (`..._TR`), Cold direct access (`OTC_OBSCD_RTSZ_DA`),
  internal outbound traffic, and the bundled inbound and Cold outbound
  items other than "Inbound Int". They are mapped from API names and values
  only.
- The official table shows a single outbound table, labelled Standard. The
  API repeats identical outbound tiers under Standard, Warm and Cold. They
  are kept as separate records because their IDs differ.
- Prices in `eu-ch2` are stored exactly as published by the API. The checked
  service-description price tables provide EU-DE and EU-NL prices, not an
  independent EU-CH2 comparison.
- Prices are read when `Fetch` runs. No history is kept.

## Errors

`Fetch` returns an error and no records if any of these happens:

- an HTTP request fails or returns a status other than 200;
- the body is not valid JSON, or `response.code` is not `Success`;
- `maxPages` is greater than 1 (paging is not supported);
- the service list is missing or empty;
- the number of items differs from `stats.recordsCount`;
- a price cannot be split, has an invalid format, or its currency differs from
  the item's currency;
- an item belongs to a group that is not in the classification table.

The three services are fetched in a fixed order and the final records are
sorted by SKU, so the output is deterministic.

## Tests

Tests use trimmed copies of real API responses in `testdata/`
(`obs.json`, `woss.json`, `coss.json`). They cover eu-de and eu-nl, one price
of each family, and the first and last storage tier. A local test server
(`httptest`) serves the files, so no test needs the internet.

Run:

```
go test ./connectors/otc/obs/
```

The tests cover parsing, price splitting, tier mapping, normalization, error
cases, and the generic connector contract (`testkit.AssertConnectorContract`).

## Sources

- T-Systems International GmbH, *T Cloud Public: Service Specifications &
  Additional Terms and Conditions*, last revised 18.11.2026 (117 pages).
  Sections used: 6.1 (p. 47), 6.1.2 (p. 48), 6.4.1 (p. 93).
  <https://www.t-cloud-public.com/_Resources/Persistent/9/5/5/7/9557d3f59a3450db4a8a39d69077ab0b6c5b41c8/t-cloud-public-servicedescription.pdf>
  Accessed 23 December 2026.
- OTC Price Calculator API reference:
  <https://docs.otc.t-systems.com/price-calculator/pc-api-ref.pdf>

## Price checks

The following sample records were compared with the official price table in
the service description (section 6.4.1, page 93, last revised 18 November
2026). The table uses GiB/month for storage and volume items, and "Piece" for
request items whose names say "per 1000".

| SKU | Region | Price in connector | Official price | Source checked | Match |
|---|---|---:|---:|---|---|
| `OTC_OBST_SP_2` | eu-de | 0.024200 EUR per GB-month | 0.024200 EUR per GiB-month (OBS Standard Space, tier 6–1,000) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBSWM_SP_2` | eu-de | 0.012650 EUR per GB-month | 0.012650 EUR per GiB-month (OBS Warm Space, tier 6–1,000) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBSWM_SP_2-eu-nl` | eu-nl | 0.008855 EUR per GB-month | 0.008855 EUR per GiB-month (OBS Warm Space, tier 6–1,000) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBST_REQ` | eu-de | 0.004730 EUR per 1000 requests | 0.004730 EUR (OBS Standard Requests per 1000, unit Piece) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBSCD_REQ` | eu-de | 0.056100 EUR per 1000 requests | 0.056100 EUR (OBS Cold Requests per 1000, unit Piece) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBST_OUTB_2` | eu-de | 0.074489 EUR per GB | 0.074489 EUR per GiB (outbound tier 2–1,000) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBSWM_ELDEL` | eu-de | 0.013200 EUR per GB-month | 0.013200 EUR per GiB/month (OBS Warm early deletion fee) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBSWM_RTSZ` | eu-de | 0.009900 EUR per GB | 0.009900 EUR per GiB/month (OBS Warm Restore Volume) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBSCD_RTSD` | eu-de | 0.068200 EUR per 1000 requests | 0.068200 EUR (OBS Cold Restore Request per 1000, unit Piece) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBSCD_RTEX` | eu-de | 13.780000 EUR per 1000 requests | 13.78 EUR (OBS Cold Restore Request Expedited per 1000, unit Piece) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBSS3CD_SP` | eu-de | 0.024200 EUR per GB-month | 0.024200 EUR per GiB/month (OBS Cold Object Storage Buffer) | Service description §6.4.1, p. 93 | Yes |
| `OTC_OBSCRR_OUTB` | eu-de | 0.022000 EUR per GB | 0.022000 EUR per GiB/month (OBS Cross Region Traffic Outbound) | Service description §6.4.1, p. 93 | Yes |

These checks establish that the listed sample amounts match the official
EU-DE/EU-NL table. They do not confirm the transition-request mapping or the
other items listed under Limitations, and they do not validate every API
record or the eu-ch2 region.
