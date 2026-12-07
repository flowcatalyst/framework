//! SQL statement naming helpers for database spans and metrics
//! (`docs/contracts/tracing.md` §6.1, §6.4).

const NAME_PREFIX: &str = "-- name: ";
const OTHER_QUERY: &str = "OTHER";

const SQL_KEYWORDS: &[&str] = &[
    "ALTER",
    "ANALYZE",
    "BEGIN",
    "CALL",
    "CLOSE",
    "COMMENT",
    "COMMIT",
    "COPY",
    "CREATE",
    "DEALLOCATE",
    "DECLARE",
    "DELETE",
    "DO",
    "DROP",
    "EXECUTE",
    "EXPLAIN",
    "FETCH",
    "GRANT",
    "INSERT",
    "LISTEN",
    "LOCK",
    "MERGE",
    "NOTIFY",
    "PREPARE",
    "RELEASE",
    "RESET",
    "REVOKE",
    "ROLLBACK",
    "SAVEPOINT",
    "SELECT",
    "SET",
    "SHOW",
    "START",
    "TRUNCATE",
    "UNLISTEN",
    "UPDATE",
    "VACUUM",
    "VALUES",
    "WITH",
];

/// Extracts the low-cardinality query name from `sql` (used for the `query` metric label and
/// [`sql_span_name`], contract §6.4).
///
/// - When `sql` (after leading whitespace) begins with `-- name: <name> :<kind>` (as emitted by
///   checked-SQL / sqlc generators), returns `<name>` if it is `1..=100` ASCII alphanumeric or
///   `_` characters, otherwise `"OTHER"`.
/// - Otherwise extracts the first SQL keyword (`SELECT`, `INSERT`, `BEGIN`, ...) in uppercase if
///   it is in the fixed allow-list, else `"OTHER"`.
#[must_use]
pub fn sql_query_name(sql: &str) -> String {
    let trimmed = sql.trim_start_matches([' ', '\t', '\r', '\n']);
    if let Some(rest) = trimmed.strip_prefix(NAME_PREFIX) {
        let end = rest.find([' ', '\t', '\r', '\n']).unwrap_or(rest.len());
        let name = &rest[..end];
        if is_valid_query_name(name) {
            return name.to_owned();
        }
        return OTHER_QUERY.to_owned();
    }

    let end = trimmed
        .bytes()
        .take(16)
        .take_while(u8::is_ascii_alphabetic)
        .count();
    let word = trimmed[..end].to_ascii_uppercase();
    if SQL_KEYWORDS.binary_search(&word.as_str()).is_ok() {
        word
    } else {
        OTHER_QUERY.to_owned()
    }
}

/// Returns the contract span name for a SQL statement: `db <name>` for checked SQL with a
/// `-- name: <name> :<kind>` header, or `db <FIRST_KEYWORD>` (or `db OTHER`) otherwise.
#[must_use]
pub fn sql_span_name(sql: &str) -> String {
    format!("db {}", sql_query_name(sql))
}

fn is_valid_query_name(name: &str) -> bool {
    !name.is_empty()
        && name.len() <= 100
        && name.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_')
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sql_keywords_are_sorted_for_binary_search() {
        assert!(SQL_KEYWORDS.windows(2).all(|w| w[0] < w[1]));
    }

    #[test]
    fn sql_span_name_matches_go_and_contract() {
        let cases = [
            (
                "-- name: GetOrder :one\nSELECT id FROM orders WHERE id = $1",
                "db GetOrder",
            ),
            (
                "\n  -- name: list_open_orders :many\nSELECT 1",
                "db list_open_orders",
            ),
            ("-- name: Bad-Name :one\nSELECT 1", "db OTHER"),
            ("-- name: \nSELECT 1", "db OTHER"),
            ("select id from orders", "db SELECT"),
            ("  INSERT INTO orders (id) VALUES ($1)", "db INSERT"),
            ("begin", "db BEGIN"),
            ("commit", "db COMMIT"),
            ("WITH x AS (SELECT 1) SELECT * FROM x", "db WITH"),
            ("-- a comment first\nSELECT 1", "db OTHER"),
            ("frobnicate the table", "db OTHER"),
            ("", "db OTHER"),
        ];
        for (sql, want) in cases {
            assert_eq!(sql_span_name(sql), want, "sql={sql:?}");
        }
    }
}
