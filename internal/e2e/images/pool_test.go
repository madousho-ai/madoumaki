//go:build integration

package images

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// IMG-1: the pool is shared, but a group sees only images its own executions met; a group that never
// met a key gets exactly the answer of a key that does not exist.
func TestIMG1_GroupSeesOnlyImagesItMet(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.group(t, groupOpts{owner: 501, stored: true})
	b := e.group(t, groupOpts{owner: 502, stored: true})
	e.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
	e.send(t, a, photo("p1", 300, 200), 1)
	png := e.onlySentImage(t)

	r := imageGet(t, a.owner, a, "p1-u").MustStatus(t, http.StatusOK)
	if string(r.Body) != string(png) {
		t.Fatalf("A's owner got %d bytes, want the %d bytes sent to the model", len(r.Body), len(png))
	}
	for h, want := range map[string]string{"Content-Type": "image/png", "X-Content-Type-Options": "nosniff", "Cache-Control": "private, max-age=3600"} {
		if got := r.Header.Get(h); got != want {
			t.Errorf("%s: %q, want %q", h, got, want)
		}
	}

	unseen := imageGet(t, b.owner, b, "p1-u").MustReason(t, http.StatusNotFound, "image_not_found")
	absent := imageGet(t, b.owner, b, "nope-u").MustReason(t, http.StatusNotFound, "image_not_found")
	if string(unseen.Body) != string(absent.Body) || unseen.Header.Get("Content-Type") != absent.Header.Get("Content-Type") {
		t.Fatalf("unseen key answers %q %s, absent key %q %s", unseen.Header.Get("Content-Type"), unseen.Body, absent.Header.Get("Content-Type"), absent.Body)
	}

	member := e.Login(t, memberID)
	pooled := imageGet(t, member, a, "p1-u").MustStatus(t, http.StatusNotFound)
	missing := imageGet(t, member, a, "nope-u").MustStatus(t, http.StatusNotFound)
	if pooled.Reason != missing.Reason || string(pooled.Body) != string(missing.Body) {
		t.Fatalf("member: pooled key %q %s, absent key %q %s", pooled.Reason, pooled.Body, missing.Reason, missing.Body)
	}

	for _, key := range []string{"a.b", strings.Repeat("a", 71)} {
		imageGet(t, a.owner, a, key).MustStatus(t, http.StatusUnprocessableEntity)
	}
	imageGet(t, a.owner, a, strings.Repeat("a", 70)).MustReason(t, http.StatusNotFound, "image_not_found")
}

// IMG-2: cleanup removes an image only when no execution record holds it and it was put more than an
// hour ago. Runs on both databases.
func TestIMG2_CleanupOnlyUnused(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.group(t, groupOpts{owner: 501, stored: true})
	e.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
	r1 := e.send(t, a, photo("p1", 300, 200), 1)
	png := e.onlySentImage(t)
	r2 := e.send(t, a, photo("p1", 300, 200), 2)
	if got := e.rows(t); got != (rows{images: 1, strong: 2}) {
		t.Fatalf("rows %+v, want one image held by two strong refs", got)
	}

	e.deleteRecords(t, a, r1.ID)
	e.Clock.Advance(2 * time.Hour)
	e.cleanup(t, 0)
	if got := e.rows(t); got != (rows{images: 1, strong: 1}) {
		t.Fatalf("rows after deleting one record %+v, want the image and one strong ref", got)
	}
	wantImage(t, a.owner, a, "p1-u", png)

	// Back to just after the put, so the grace below is measured from the put as it would be in production.
	e.Clock.Advance(-2 * time.Hour)
	e.deleteRecords(t, a, r2.ID)
	e.cleanup(t, 0)
	e.Clock.Advance(59 * time.Minute)
	e.cleanup(t, 0)
	if got := e.rows(t); got != (rows{images: 1}) {
		t.Fatalf("rows within the grace %+v, want the image without refs", got)
	}
	if files := e.poolFiles(t, "p1-u"); len(files) != 1 {
		t.Fatalf("pool files within the grace %v, want 1", files)
	}

	e.Clock.Advance(time.Minute)
	e.cleanup(t, 1)
	if got := e.rows(t); got != (rows{}) {
		t.Fatalf("rows after the grace %+v, want none", got)
	}
	if files := e.poolFiles(t, "p1-u"); len(files) != 0 {
		t.Fatalf("pool files after the grace %v, want none", files)
	}
}

// IMG-3: an avatar already in the pool is not downloaded again; both executions send the model the
// same bytes. The sender profile, avatar included, is always looked up.
func TestIMG3_PooledAvatarNotDownloadedAgain(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.group(t, groupOpts{owner: 501, stored: true})
	e.TG.SetUserBio(memberID, "hi")
	e.TG.SetUserAvatar(memberID, "av", "av-u")
	e.TG.AddFile("av", "av-u", pngOf(t, 160, 160))

	tr := e.send(t, a, photoless("第一条"), 1).Trace
	if it := imageEntry(t, tr, "sender_avatar"); it.Status != "ok" || it.Key == nil || *it.Key != "av-u" || !it.Stored {
		t.Fatalf("first avatar entry %+v, want ok stored av-u", it)
	}
	first := e.onlySentImage(t)
	tr = e.send(t, a, photoless("第二条"), 2).Trace
	if it := imageEntry(t, tr, "sender_avatar"); it.Status != "ok" || it.Key == nil || *it.Key != "av-u" || !it.Stored {
		t.Fatalf("second avatar entry %+v, want ok stored av-u", it)
	}
	if second := e.onlySentImage(t); string(second) != string(first) {
		t.Fatal("the two executions sent different avatar bytes")
	}
	if n := e.TG.Downloads("av"); n != 1 {
		t.Fatalf("avatar downloaded %d times, want 1", n)
	}
}

// IMG-4: a group without image storage borrows a pooled image through a weak ref, which does not keep
// the image alive once the storing group lets go of it.
func TestIMG4_WeakRefDoesNotExtendLife(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.group(t, groupOpts{owner: 501, stored: true})
	b := e.group(t, groupOpts{owner: 502, stored: false})
	e.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
	ra := e.send(t, a, photo("p1", 300, 200), 1)
	png := e.onlySentImage(t)
	wantNoImage(t, b.owner, b, "p1-u")

	tr := e.send(t, b, photo("p1", 300, 200), 1).Trace
	if it := imageEntry(t, tr, "photo"); it.Status != "ok" || !it.Stored {
		t.Fatalf("B's image entry %+v, want ok and stored", it)
	}
	if got := e.onlySentImage(t); string(got) != string(png) {
		t.Fatal("B sent the model other bytes than A")
	}
	if n := e.TG.Downloads("p1"); n != 1 {
		t.Fatalf("downloaded %d times, want 1", n)
	}
	if got := e.rows(t); got != (rows{images: 1, strong: 1, weak: 1}) {
		t.Fatalf("rows %+v, want one image, A's strong ref and B's weak ref", got)
	}
	wantImage(t, b.owner, b, "p1-u", png)

	e.deleteRecords(t, a, ra.ID)
	e.Clock.Advance(2 * time.Hour)
	e.cleanup(t, 1)
	wantNoImage(t, b.owner, b, "p1-u")
	if got := e.rows(t); got.images != 0 {
		t.Fatalf("rows %+v, want no pool image", got)
	}
}

// IMG-5: a pool row whose file is gone makes the next real execution download the image again and
// write the file back.
func TestIMG5_LostFileRepaired(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.group(t, groupOpts{owner: 501, stored: true})
	e.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
	e.send(t, a, photo("p1", 300, 200), 1)
	png := e.onlySentImage(t)
	e.removePoolFile(t, "p1-u")

	tr := e.send(t, a, photo("p1", 300, 200), 2).Trace
	if it := imageEntry(t, tr, "photo"); it.Status != "ok" || !it.Stored {
		t.Fatalf("image entry %+v, want ok and stored", it)
	}
	if n := e.TG.Downloads("p1"); n != 2 {
		t.Fatalf("downloaded %d times, want 2", n)
	}
	if files := e.poolFiles(t, "p1-u"); len(files) != 1 {
		t.Fatalf("pool files %v, want the file written back", files)
	}
	wantImage(t, a.owner, a, "p1-u", png)
}

// IMG-6: an image over 16M pixels after decoding is marked too_large and not downloaded again; a
// temporary download failure leaves no mark.
func TestIMG6_OversizeMark(t *testing.T) {
	t.Parallel()
	t.Run("too_large", func(t *testing.T) {
		t.Parallel()
		e := start(t)
		a := e.group(t, groupOpts{owner: 501, stored: true})
		e.TG.AddFile("big", "big-u", grayPNG(t, 4001, 4000))
		for n := 1; n <= 2; n++ {
			tr := e.send(t, a, photo("big", 1280, 1280), n).Trace
			if it := imageEntry(t, tr, "photo"); it.Status != "too_large" || it.Key != nil {
				t.Fatalf("run %d: image entry %+v, want too_large without a key", n, it)
			}
			if n := e.TG.Downloads("big"); n != 1 {
				t.Fatalf("downloaded %d times, want 1", n)
			}
			if got := e.rows(t); got != (rows{oversize: 1}) {
				t.Fatalf("rows %+v, want one oversize mark", got)
			}
		}
	})
	t.Run("edge", func(t *testing.T) {
		t.Parallel()
		e := start(t)
		a := e.group(t, groupOpts{owner: 501, stored: true})
		e.TG.AddFile("ok", "ok-u", grayPNG(t, 4000, 4000))
		tr := e.send(t, a, photo("ok", 1280, 1280), 1).Trace
		if it := imageEntry(t, tr, "photo"); it.Status != "ok" {
			t.Fatalf("16,000,000 pixels: image entry %+v, want ok", it)
		}
		if got := e.rows(t); got.oversize != 0 {
			t.Fatalf("rows %+v, want no oversize mark", got)
		}
	})
	t.Run("temporary_failure", func(t *testing.T) {
		t.Parallel()
		e := start(t)
		a := e.group(t, groupOpts{owner: 501, stored: true})
		e.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
		e.TG.SetFileMode("p1", faketg.FileServerError)
		for n := 1; n <= 2; n++ {
			tr := e.send(t, a, photo("p1", 300, 200), n).Trace
			if it := imageEntry(t, tr, "photo"); it.Status != "failed" {
				t.Fatalf("run %d: image entry %+v, want failed", n, it)
			}
			if d := e.TG.Downloads("p1"); d != n {
				t.Fatalf("run %d: downloaded %d times, want %d", n, d, n)
			}
		}
		if got := e.rows(t); got != (rows{}) {
			t.Fatalf("rows %+v, want none", got)
		}
	})
}

// IMG-7: a dry run only reads the pool: pooled images are used as they are, others are downloaded,
// and no image, ref or oversize mark is written or repaired.
func TestIMG7_DryRunReadsPoolOnly(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.group(t, groupOpts{owner: 501, stored: true})
	b := e.group(t, groupOpts{owner: 502, stored: false})
	e.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
	e.TG.AddFile("p2", "p2-u", pngOf(t, 200, 300))
	e.send(t, a, photo("p1", 300, 200), 1)
	png := e.onlySentImage(t)
	pooled := e.send(t, b, photo("p1", 300, 200), 1).ID
	unpooled := e.send(t, b, photo("p2", 200, 300), 2).ID
	before := e.rows(t)
	if before != (rows{images: 1, strong: 1, weak: 1}) {
		t.Fatalf("rows %+v, want p1 pooled with A's strong and B's weak ref", before)
	}

	tr := e.dryRun(t, b, pooled)
	if it := imageEntry(t, tr, "photo"); it.Status != "ok" || it.Stored {
		t.Fatalf("pooled: image entry %+v, want ok and not stored", it)
	}
	if got := e.onlySentImage(t); string(got) != string(png) {
		t.Fatal("pooled: the dry run sent other bytes than the pooled image")
	}
	if n := e.TG.Downloads("p1"); n != 1 {
		t.Fatalf("pooled: p1 downloaded %d times, want 1", n)
	}

	tr = e.dryRun(t, b, unpooled)
	if it := imageEntry(t, tr, "photo"); it.Status != "ok" {
		t.Fatalf("not pooled: image entry %+v, want ok", it)
	}
	if n := e.TG.Downloads("p2"); n != 2 {
		t.Fatalf("not pooled: p2 downloaded %d times, want 2 (B's execution and the dry run)", n)
	}

	e.TG.SetFileMode("p2", faketg.FileTooBig)
	tr = e.dryRun(t, b, unpooled)
	if it := imageEntry(t, tr, "photo"); it.Status != "too_large" {
		t.Fatalf("too big: image entry %+v, want too_large", it)
	}

	e.removePoolFile(t, "p1-u")
	tr = e.dryRun(t, b, pooled)
	if it := imageEntry(t, tr, "photo"); it.Status != "ok" {
		t.Fatalf("lost file: image entry %+v, want ok", it)
	}
	if n := e.TG.Downloads("p1"); n != 2 {
		t.Fatalf("lost file: p1 downloaded %d times, want 2", n)
	}
	if files := e.poolFiles(t, "p1-u"); len(files) != 0 {
		t.Fatalf("lost file: pool files %v after the dry run, want it still missing", files)
	}
	e.Settle(t)
	if got := e.rows(t); got != before {
		t.Fatalf("rows after the dry runs %+v, want %+v", got, before)
	}
}
