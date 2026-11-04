package account_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/account"
)

func TestListPublicUsersIsBoundedAndCredentialFree(t *testing.T) {
	core, repo := setupPublicUserCore(t)
	for _, name := range []string{"alpha", "beta", "gamma"} {
		if _, err := core.Register(context.Background(), name, "secret-"+name); err != nil {
			t.Fatal(err)
		}
	}

	page, err := core.ListPublicUsers(context.Background(), 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Users) != 2 || !page.HasMore || page.NextOffset != 2 {
		t.Fatalf("unexpected page: %+v", page)
	}
	for _, profile := range page.Users {
		record, ok := repo.rawByID(profile.UserID)
		if !ok {
			t.Fatalf("missing record %s", profile.UserID)
		}
		serialized := profile.UserID + "|" + profile.Name + "|" + profile.DisplayName
		if strings.Contains(serialized, record.PasswordHash) || strings.Contains(serialized, "secret-") {
			t.Fatalf("public profile leaked credentials: %q", serialized)
		}
	}
}

func TestListPublicUsersRejectsUnboundedPagination(t *testing.T) {
	core, _ := setupPublicUserCore(t)
	for _, tc := range []struct{ offset, limit int }{{-1, 1}, {0, -1}, {0, 101}} {
		if _, err := core.ListPublicUsers(context.Background(), tc.offset, tc.limit); !errors.Is(err, account.ErrInvalidPagination) {
			t.Fatalf("offset=%d limit=%d error=%v", tc.offset, tc.limit, err)
		}
	}
}

func setupPublicUserCore(t *testing.T) (account.Account, *memRepo) {
	t.Helper()
	repo := newMemRepo()
	clock := newFakeClock()
	signer, err := newTestSigner(clock)
	if err != nil {
		t.Fatal(err)
	}
	hasher := account.NewArgon2idHasherWithParams(8, 1, 1)
	return account.NewAccountCore(repo, hasher, signer, clock), repo
}
