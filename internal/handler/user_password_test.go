package handler

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func TestReaderPasswordResetRequiresAdminAndExpiresOnlyReaderSessions(t *testing.T) {
	f := newShelfFixture(t)
	reader := f
	reader.cookie = createWorkTestUserSession(t, "reader-target", "reader-target-session")
	other := f
	other.cookie = createWorkTestUserSession(t, "reader-other", "reader-other-session")
	body := gin.H{"action": "resetReaderPassword", "userId": "reader-target", "newPassword": "temporary-pass-123", "oldPassword": "incorrect"}
	other.request("PUT", "auth/users", body, 403, nil)
	f.request("PUT", "auth/users", body, 403, nil)
	body["oldPassword"] = "password123"
	body["userId"] = storeTestAdminUserID(t)
	f.request("PUT", "auth/users", body, 403, nil)
	body["userId"] = "reader-target"
	f.request("PUT", "auth/users", body, 200, nil)
	u, err := store.GetUserByID("reader-target")
	if err != nil || u == nil || bcrypt.CompareHashAndPassword([]byte(u.Password), []byte("temporary-pass-123")) != nil {
		t.Fatal("reader password was not updated")
	}
	if s, _, err := store.GetSessionWithUser(reader.cookie); err != nil || s != nil {
		t.Fatal("target session still active")
	}
	for _, session := range []string{f.cookie, other.cookie} {
		if s, _, err := store.GetSessionWithUser(session); err != nil || s == nil {
			t.Fatal("unrelated session lost")
		}
	}
}
