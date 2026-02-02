# CSV Importer

## Overview

The importer reads CSV files and bulk-loads data into PostgreSQL using the COPY protocol for high throughput.

## Import Mode

**APPEND-ONLY**: The importer always appends new rows. It does not update or delete existing data.

**Atomic Transactions**: Each import runs in a single transaction. If any batch fails, the entire import is rolled back.

**No Idempotency**: Re-importing the same CSV will create duplicate records. Ensure you only import each file once.

## CSV Format

Expected columns (header row required):

```csv
user_id,segmentation_type,segmentation_name,data
1,specialty,Cardiologia,{"code":"123"}
1,drug,Aspirina,{"dosage":"100mg"}
```

| Column | Type | Description |
|--------|------|-------------|
| `user_id` | integer | User identifier |
| `segmentation_type` | string | Type: `specialty`, `drug`, or `patient` |
| `segmentation_name` | string | Display name |
| `data` | JSON | Additional metadata |

## Segmentation Types

The importer accepts any string as `segmentation_type`. However, only three types are recognized by the API:

| Type | API Field |
|------|-----------|
| `specialty` | `specialties[]` |
| `drug` | `drugs[]` |
| `patient` | `patients[]` |

**Unknown types**: Rows with unrecognized types are stored in the database but silently dropped when building API responses. A warning is logged for each dropped row.

## Error Handling

**Default Mode** (STRICT_MODE=false):
- Invalid rows are logged and skipped
- Import continues with remaining valid rows
- Import stats show error count

**Strict Mode** (STRICT_MODE=true):
- First parse error causes immediate failure
- Entire import is rolled back
- Use for data validation before production import

## Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `CSV_PATH` | `.testdata/segmentations.csv` | Path to CSV file |
| `BATCH_SIZE` | `10000` | Rows per COPY batch |
| `STRICT_MODE` | `false` | Fail on first error |
| `DATABASE_URL` | - | PostgreSQL connection string |

## Performance

Benchmarked throughput on SSD with batch size of 10,000:

| Dataset | Rows | Duration | Throughput |
|---------|------|----------|------------|
| Small | 1M | ~6s | ~155,000 rows/sec |
| Large | 10M | ~78s | ~128,000 rows/sec |

**Throughput Notes:**
- Throughput decreases slightly as the dataset grows due to:
  - Index maintenance (B-tree growth)
  - WAL (Write-Ahead Log) pressure
  - PostgreSQL checkpoint activity
- Single-threaded design ensures atomicity and simplicity
- For horizontal scaling, partition input files and run parallel imports

## Usage

### Using Mise Tasks (Recommended)

```bash
# Reset database and import 1M rows (from .testdata/segmentations.csv)
mise run seed:1m

# Reset database and import 10M rows (from .testdata/segmentations_10m.csv)
mise run seed:10m

# Just run the importer (appends to existing data)
mise run import
```

### Manual Execution

```bash
# Import with default settings
go run cmd/importer/main.go

# Custom path
CSV_PATH=/data/users.csv go run cmd/importer/main.go

# Strict validation (fails on first error)
STRICT_MODE=true go run cmd/importer/main.go

# Custom batch size (default 10,000)
BATCH_SIZE=50000 go run cmd/importer/main.go

# Full options
CSV_PATH=data.csv BATCH_SIZE=10000 STRICT_MODE=true go run cmd/importer/main.go
```

### Connection Pool Configuration

The importer uses a minimal connection pool optimized for single-threaded execution:

| Variable | Default | Description |
|----------|---------|-------------|
| `DB_MAX_CONNS` | `2` | Maximum connections (only 1 used) |
| `DB_MIN_CONNS` | `1` | Minimum connections |
| `DB_MAX_CONN_LIFETIME` | `1h` | Prevent mid-import disconnects |
| `DB_MAX_CONN_IDLE_TIME` | `30m` | Connection rarely idle |

Unlike the API server, the importer only needs 1 connection throughout its lifecycle since all COPY batches run sequentially in a single transaction.
