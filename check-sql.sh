#!/bin/sh
if grep -rnE '\.(Exec|Query|QueryRow|SendBatch|CopyFrom)\(' --include='*.go' . | grep -vE '^\./internal/database/(db/|databasetest/|database_test\.go)'; then
  echo "Put SQL in internal/database/queries and run sqlc generate"
  exit 1
fi
