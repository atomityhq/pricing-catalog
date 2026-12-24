# Open Telekom Cloud EVS connector

## Authoritative sources

The deterministic fixture is transcribed from the provider's public English
service description and price list:

- [T Cloud Public Service Description and price list](https://www.t-cloud-public.com/_Resources/Persistent/5/b/4/9/5b49ccec9ceef6d52f461deff50098200b81665f/t-cloud-public-servicedescription.pdf)
  - Section 3.3.2 describes EVS disk types and performance characteristics.
  - Section 6.4.3 lists regional prices, units, and GP SSD v2 allowances.
  - The document is marked "Last revised: 09.10.2026".
- [Pricing Models: Storage](https://www.t-cloud-public.com/en/prices/pricing-models/storage)
  - Explains the average allocated storage and hourly proration model.
- [Elastic Volume Service product page](https://www.t-cloud-public.com/en/products-services/core-services/elastic-volume-service)
  - Product overview and service lifecycle announcements.

The PDF URL and revision are retained on every normalized record through
`Source` and `Attributes.source_revision`.

## Pricing model and scope

The fixture covers the published EVS rows for EU-DE and EU-NL in section 6.4.3.
Prices are EUR. Capacity prices use GiB/month and are based on average
allocated capacity over the calendar month. The provider prorates by hours
provisioned; a stopped VM does not stop storage billing while its volume
remains allocated.

The fixture preserves these disk types as separate SKUs:

- Common I/O
- High I/O
- General Purpose SSD
- General Purpose SSD v2
- Ultra-High I/O
- Extreme SSD

GP SSD v2 has three independent meters: allocated space, provisioned IOPS,
and provisioned throughput. The source lists 3,000 IOPS and 125 MB/s as
included allowances. Incremental IOPS and throughput are represented as
separate records with their billing units, pricing dimensions, and allowance
thresholds. The provider price table labels those meters "Piece"; its notes
specify the monthly provisioned-unit basis and identify throughput in MiB/s.
The connector represents these as `iops-month` and `mibps-month`, with the
first chargeable quantities beginning above the included allowances.

## Regions and purchase models

The price table has EU-DE and EU-NL columns. Entries marked `n.a.` are not
emitted as zero-price records. Region names are normalized to `eu-de` and
`eu-nl`.

The source table exposes the EVS rows as usage-based capacity/performance
meters. They are represented as `on_demand`. The connector does not invent
reserved-package prices; reserved offerings must only be added if the
authoritative EVS source explicitly lists them.

## Lifecycle and availability

The provider's EVS product page announces Common I/O decommissioning on
31 December 2026. The price list revised 9 October 2026 still contains a
Common I/O price row, so it is retained with a lifecycle note rather than
silently discarded. Presence in the price list does not imply that new
volumes can be ordered after the announced date.

The provider marks Extreme SSD in EU-NL as limited availability requiring
customer-support activation. That restriction is retained in record
attributes.

## Backup scope

Volume Backup Service (VBS/CSBS) is a separate storage service and has its
own pricing rows. Those rows are not folded into EVS disk prices. A future
backup connector should model them independently to avoid conflating
volume capacity with backup capacity.

## Tests\n\nRun the connector contract and normalization tests with:\n\n```bash\ngo test ./connectors/otc/evs/...\n```\n\n## Limitations

- The checked-in fixture is a deterministic transcription of the provider
  PDF, not a live PDF scraper. CI remains independent of provider uptime and
  document layout. A maintainer refresh should compare the PDF revision and
  fixture before releasing a new catalog version.
- The connector parses this normalized source fixture; it does not download
  or scrape the PDF itself.
- The schema preserves published unit prices and GP SSD v2 allowances but
  does not calculate an invoice. Minimum volume sizes, allowed performance
  configurations, and rounding rules remain provider billing concerns.
