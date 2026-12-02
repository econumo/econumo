package cli

import (
	"context"
	"testing"
)

func TestConnectAll_ConnectsMissingPairsIdempotently(t *testing.T) {
	cliEnv(t)
	ctx := context.Background()
	c, err := newContainer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	var ids [3]string
	for i, email := range []string{"a@example.test", "b@example.test", "c@example.test"} {
		id, err := c.user.AdminCreateUser(ctx, "User", email, "secretpass")
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id.String()
	}
	users, err := c.users.ListActiveUserIDs(ctx)
	if err != nil || len(users) != 3 {
		t.Fatalf("active users = %v, %v", users, err)
	}
	if err := c.links.ConnectUsers(ctx, users[0], users[1]); err != nil {
		t.Fatal(err)
	}

	if n, err := connectAll(ctx, c); err != nil || n != 2 {
		t.Fatalf("first run created %d, %v; want 2", n, err)
	}
	if n, err := connectAll(ctx, c); err != nil || n != 0 {
		t.Fatalf("second run created %d, %v; want 0", n, err)
	}
}
