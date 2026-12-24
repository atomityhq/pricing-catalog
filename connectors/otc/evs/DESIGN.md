# OTC EVS connector

## Source

The fixture in `testdata/source.json` is based on the Open Telekom Cloud
service description and price list:

- [Service description and price list](https://www.t-cloud-public.com/_Resources/Persistent/5/b/4/9/5b49ccec9ceef6d52f461deff50098200b81665f/t-cloud-public-servicedescription.pdf)
- [Storage pricing model](https://www.t-cloud-public.com/en/prices/pricing-models/storage)
- [Elastic Volume Service](https://www.t-cloud-public.com/en/products-services/core-services/elastic-volume-service)

The price list used for the fixture was revised on 9 October 2026. Its URL
and revision are kept in the records so the source can be checked later.

## What is included

The fixture contains the published EU-DE and EU-NL EVS prices in EUR. It
keeps the disk types separate: Common I/O, High I/O, GP SSD, GP SSD v2,
Ultra-High I/O and Extreme SSD.

GP SSD v2 has separate prices for storage capacity, additional IOPS and
additional throughput. The source includes 3,000 IOPS and 125 MiB/s.
Those allowances are kept in the record dimensions, and the chargeable
tiers start above them.

Capacity is priced per GiB-month. The source's IOPS and throughput rows
are represented separately as IOPS-month and MiB/s-month.

The EU-NL Common I/O price is listed as unavailable (`n.a.`), so there
is no record for it. Extreme SSD in EU-NL is listed with limited
availability; that note is kept in the record.

The provider has announced the end of Common I/O. It is still present in
the October 2026 price list, so the fixture keeps the price and includes
the lifecycle note.

## What is not included

This connector does not include VBS/CSBS backup prices because backup is
a separate service. It also does not add reserved prices that are not
listed in the EVS price table.

The fixture is a checked-in copy of the relevant price rows, not a live
PDF downloader. This keeps tests repeatable. If the provider changes its
prices, the fixture should be reviewed against the latest price list.

## Tests

Run:

```bash
go test ./connectors/otc/evs/...
```
