#!/bin/sh
if grep -rnE '\.(Exec|Query|QueryRow|Prepare)(Context)?\(([^)]|$)|\.(SendBatch|CopyFrom|Queue|ExecParams|ExecPrepared)\(|QueryExecMode' --include='*.go' . | grep -vE '^\./internal/database/(db/|databasetest/|database_test\.go|pool\.go)'; then
  echo "Put SQL in internal/database/queries and run sqlc generate"
  exit 1
fi
if grep -rniE '\b(execute|plpgsql|quote_ident|quote_literal)\b|\bformat[[:space:]]*\(' internal/database/queries internal/database/migrations; then
  echo "Do not build SQL from strings inside the database"
  exit 1
fi
