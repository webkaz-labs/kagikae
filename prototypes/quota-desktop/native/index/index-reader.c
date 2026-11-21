#include <sqlite3.h>
#include <stdio.h>
#include <string.h>

#define PATH_LIMIT 4096

static int valid_id(const char *id) {
    size_t n = strlen(id);
    if (n == 0 || n > 128)
        return 0;
    for (size_t i = 0; i < n; i++) {
        unsigned char ch = (unsigned char)id[i];
        if (!((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
              (ch >= '0' && ch <= '9') || (i != 0 && (ch == '_' || ch == '-'))))
            return 0;
    }
    return 1;
}

static int progress(void *budget) {
    int *remaining = budget;
    return --*remaining <= 0;
}

static int exec_fixed(sqlite3 *db, const char *sql) {
    return sqlite3_exec(db, sql, NULL, NULL, NULL) == SQLITE_OK;
}

static int sample(sqlite3 *db, sqlite3_stmt *version, sqlite3_stmt *lookup) {
    char path[PATH_LIMIT + 1] = {0};
    int n = 0;
    int ok = exec_fixed(db, "BEGIN");
    sqlite3_int64 generation = -1;
    if (ok && sqlite3_step(version) == SQLITE_ROW) {
        generation = sqlite3_column_int64(version, 0);
        ok = sqlite3_step(version) == SQLITE_DONE;
    } else {
        ok = 0;
    }
    if (sqlite3_reset(version) != SQLITE_OK)
        ok = 0;
    if (ok) {
        int rc = sqlite3_step(lookup);
        if (rc == SQLITE_ROW) {
            const unsigned char *value = sqlite3_column_text(lookup, 0);
            n = sqlite3_column_bytes(lookup, 0);
            if (value == NULL || n <= 0 || n > PATH_LIMIT ||
                memchr(value, '\0', (size_t)n) || memchr(value, '\n', (size_t)n) ||
                memchr(value, '\t', (size_t)n) || memchr(value, '\r', (size_t)n)) {
                ok = 0;
            } else {
                memcpy(path, value, (size_t)n);
                ok = sqlite3_step(lookup) == SQLITE_DONE;
            }
        } else {
            ok = rc == SQLITE_DONE;
        }
    }
    if (sqlite3_reset(lookup) != SQLITE_OK)
        ok = 0;
    if (!ok || !exec_fixed(db, "COMMIT")) {
        exec_fixed(db, "ROLLBACK");
        return 0;
    }
    return printf("%lld\t%s\n", generation, path) >= 0 && fflush(stdout) == 0;
}

int main(int argc, char **argv) {
    sqlite3 *db = NULL;
    sqlite3_stmt *version = NULL, *lookup = NULL;
    int status = 1;
    int budget = 200;
    if (argc != 3 || !valid_id(argv[1]) || argv[2][0] != '/' || strlen(argv[2]) > PATH_LIMIT)
        return 1;
    if (sqlite3_open_v2(argv[2], &db, SQLITE_OPEN_READONLY | SQLITE_OPEN_NOFOLLOW, NULL) != SQLITE_OK ||
        sqlite3_db_readonly(db, "main") != 1 ||
        sqlite3_busy_timeout(db, 100) != SQLITE_OK ||
        !exec_fixed(db, "PRAGMA query_only=ON; PRAGMA trusted_schema=OFF; PRAGMA temp_store=MEMORY;")) {
        goto done;
    }
    sqlite3_limit(db, SQLITE_LIMIT_LENGTH, 1 << 20);
    sqlite3_progress_handler(db, 1000, progress, &budget);
    // Retain the indexed lookup, then enforce bytes and type independently of schema collation.
    if (sqlite3_prepare_v2(db, "PRAGMA data_version", -1, &version, NULL) != SQLITE_OK ||
        sqlite3_prepare_v2(db, "SELECT rollout_path FROM threads WHERE id=?1 AND typeof(id)='text' "
                              "AND CAST(id AS BLOB)=CAST(?1 AS BLOB) AND archived=0 LIMIT 2",
                          -1, &lookup, NULL) != SQLITE_OK ||
        sqlite3_bind_text(lookup, 1, argv[1], -1, SQLITE_STATIC) != SQLITE_OK) {
        goto done;
    }
    puts("READY");
    if (fflush(stdout))
        goto done;
    for (int request; (request = getchar()) != EOF;) {
        if (getchar() != '\n')
            goto done;
        if (request == 'X') {
            status = 0;
            break;
        }
        budget = 200;
        if (request != 'Q' || !sample(db, version, lookup)) {
            goto done;
        }
    }
done:
    if (sqlite3_finalize(lookup) != SQLITE_OK)
        status = 1;
    if (sqlite3_finalize(version) != SQLITE_OK)
        status = 1;
    if (sqlite3_close(db) != SQLITE_OK)
        status = 1;
    return status;
}
