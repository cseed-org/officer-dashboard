package live

import (
	"context"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

// The recheck reads the database, which closes once the handlers have returned.
func TestTheStreamEndsAfterItsRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := New(func(context.Context, string, string) (bool, error) { return true, nil }, nil)
		checking, release, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(ended)
			h.ServeStream(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/live", nil), User{ID: "u"}, func(ctx context.Context) (bool, error) {
				close(checking)
				<-release
				return false, ctx.Err()
			})
		}()
		<-checking
		h.Close()
		synctest.Wait()
		select {
		case <-ended:
			t.Error("the stream ended while its session check ran")
		default:
		}
		close(release)
		time.Sleep(2 * Heartbeat)
		synctest.Wait()
		select {
		case <-ended:
		default:
			t.Error("the stream did not end")
		}
	})
}
