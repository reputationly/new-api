package model

import (
	"os"
	"testing"
)

func TestRedeemExternalConcurrentMySQL(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set TEST_MYSQL_DSN to run the MySQL concurrent redemption test")
	}
	db := openPointsExternalDB(t, "mysql", dsn)
	assertConcurrentQuotaRedeemOnce(t, db)
}

func TestRedeemExternalConcurrentPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TEST_POSTGRES_DSN to run the Postgres concurrent redemption test")
	}
	db := openPointsExternalDB(t, "postgres", dsn)
	assertConcurrentQuotaRedeemOnce(t, db)
}
