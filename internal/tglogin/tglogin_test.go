package tglogin

import (
	"strconv"
	"testing"
	"time"
)

func TestSignAndCheck(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	fields := Sign("900000001:LOCAL_SIMULATOR_TOKEN", map[string]string{
		"id":         "2001",
		"first_name": "甲",
		"username":   "admin_a",
		"auth_date":  strconv.FormatInt(now.Unix(), 10),
	})
	if err := Check("900000001:LOCAL_SIMULATOR_TOKEN", fields, now); err != nil {
		t.Fatal(err)
	}
	fields["id"] = "7000000001"
	if err := Check("900000001:LOCAL_SIMULATOR_TOKEN", fields, now); err == nil {
		t.Fatal("tampered id must fail")
	}
}

func TestRejectsBareIdentity(t *testing.T) {
	now := time.Now()
	err := Check("token", map[string]string{"id": "7000000001", "first_name": "自报"}, now)
	if err == nil {
		t.Fatal("bare id must fail")
	}
	stale := Sign("token", map[string]string{
		"id":        "2001",
		"auth_date": strconv.FormatInt(now.Add(-48*time.Hour).Unix(), 10),
	})
	if err := Check("token", stale, now); err == nil {
		t.Fatal("stale login must fail")
	}
}
