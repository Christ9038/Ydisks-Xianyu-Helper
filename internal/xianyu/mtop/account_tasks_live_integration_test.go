package mtop

import (
	"context"
	"os"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestLivePolishAccount is opt-in because it calls the real Xianyu APIs and
// changes the selected account's daily polish state. It never logs credentials.
// TestLivePolishAccount 封装TestLivePolish账号业务协调。
func TestLivePolishAccount(t *testing.T) {
	if os.Getenv("TEST_XIANYU_LIVE") != "1" {
		t.Skip("set TEST_XIANYU_LIVE=1 to run against a real account")
	}
	// dbURL 用于本次流程后续判断的dbURL
	dbURL := os.Getenv("TEST_XIANYU_DB_URL")
	// accountID 用于本次流程后续判断的账号ID
	accountID := os.Getenv("TEST_XIANYU_ACCOUNT_ID")
	if dbURL == "" || accountID == "" {
		t.Fatal("TEST_XIANYU_DB_URL and TEST_XIANYU_ACCOUNT_ID are required")
	}
	// ctx、cancel 用于本次流程后续判断的ctx、cancel
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// database、dialect、err 用于本次流程后续判断的database、dialect、err
	database, dialect, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	defer database.Close()
	// store 用于本次流程后续判断的store
	store := db.NewStore(database, dialect)
	// cookies、err 用于本次流程后续判断的cookies、err
	cookies, err := store.Cookies.GetValue(ctx, accountID)
	if err != nil {
		t.Fatalf("read account credentials: %v", err)
	}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{}
	// before、err 是擦亮前的账号状态。
	before, err := client.FetchPolishState(ctx, cookies)
	if err != nil {
		t.Fatalf("read polish state: %v", err)
	}
	if before.Polished {
		t.Skip("账号今天已经擦亮")
	}
	// result、err 是擦亮受理结果。
	result, err := client.PolishAccount(ctx, before.UpdatedCookies, before.AccountType == PolishAccountNormal)
	if err != nil {
		t.Fatalf("polish account: %v", err)
	}
	// after、err 是擦亮后的账号状态。
	after, err := client.FetchPolishState(ctx, result.UpdatedCookies)
	if err != nil || !after.Polished {
		t.Fatalf("polish not effective: state=%+v err=%v", after, err)
	}
}
