# MySQL Table Design Conventions

## Overview

A baseline set of MySQL table structure conventions. Every new table must follow these rules, no exceptions.

## Required Standard Fields

Every table must include the following fields:

```sql
  id            BIGINT AUTO_INCREMENT PRIMARY KEY,
  -- ... business fields ...
  created_by    VARCHAR(128) DEFAULT '' COMMENT 'creator',
  created_at    DATETIME DEFAULT CURRENT_TIMESTAMP COMMENT 'creation time',
  updated_by    VARCHAR(128) DEFAULT '' COMMENT 'last modifier',
  updated_at    DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT 'last modification time',
  is_deleted    TINYINT NOT NULL DEFAULT 0 COMMENT '0=normal, 1=logically deleted'
```

| Field | Type | Purpose |
|-------|------|---------|
| `id` | BIGINT AUTO_INCREMENT PRIMARY KEY | Unified auto-increment primary key, ensures InnoDB clustered index sequential writes |
| `created_by` | VARCHAR(128) | Record creator |
| `created_at` | DATETIME DEFAULT CURRENT_TIMESTAMP | Creation time |
| `updated_by` | VARCHAR(128) | Last modifier |
| `updated_at` | DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP | Last modification time |
| `is_deleted` | TINYINT NOT NULL DEFAULT 0 | Logical deletion: 0=normal, 1=deleted (or use a nullable `deleted_at DATETIME`, NULL = not deleted) |

## Primary Key Convention

- Primary key is always `id BIGINT AUTO_INCREMENT`
- Business identifiers (e.g. `product_id`, `order_no`) use `UNIQUE KEY`, never `PRIMARY KEY`

```sql
-- correct
CREATE TABLE product_info (
  id            BIGINT AUTO_INCREMENT PRIMARY KEY,
  product_id    VARCHAR(128) NOT NULL,
  product_name  VARCHAR(512) DEFAULT '',
  -- ... standard fields ...
  UNIQUE KEY uk_product_id (product_id)
);

-- wrong: business field as primary key
CREATE TABLE product_info (
  product_id    VARCHAR(128) PRIMARY KEY,
  product_name  VARCHAR(512) DEFAULT ''
);
```

## Table Template

```sql
CREATE TABLE {table_name} (
  id            BIGINT AUTO_INCREMENT PRIMARY KEY,

  -- business fields here

  created_by    VARCHAR(128) DEFAULT '',
  created_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
  updated_by    VARCHAR(128) DEFAULT '',
  updated_at    DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  is_deleted    TINYINT NOT NULL DEFAULT 0,

  -- indexes here
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

## Altering Tables

- **Never use `AFTER` (or `FIRST`) when adding columns.** New columns are simply appended at the end; column order has no business meaning, and `AFTER` forces a full table rebuild / lock on large production tables. Keep `COMMENT` and other clauses.

```sql
-- correct: no AFTER, columns appended
ALTER TABLE article
  ADD COLUMN tag_ids VARCHAR(512) NOT NULL DEFAULT '' COMMENT '...',
  ADD COLUMN summary MEDIUMTEXT COMMENT '...';

-- wrong: AFTER pins column position, triggers table rebuild
ALTER TABLE article
  ADD COLUMN tag_ids VARCHAR(512) NOT NULL DEFAULT '' COMMENT '...' AFTER author_id;
```

## Common Mistakes

| Mistake | Fix |
|---------|-----|
| Using business field as PRIMARY KEY | Add `id` auto-increment, business field uses UNIQUE KEY |
| Missing `is_deleted` (or `deleted_at`) field | Always add, even for append-only tables like audit logs |
| Missing `updated_by`/`updated_at` | Always add, even if table "won't be updated" — conventions override assumptions |
| Missing `created_by` | Always add for audit traceability |
| Using `AFTER`/`FIRST` in `ADD COLUMN` | Drop it — append columns at the end, never pin position |
