package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
)

// counted tells how much of a body was read.
type counted struct {
	r io.Reader
	n int
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestUploadLimit(t *testing.T) {
	const filesPath, limit, usual = "/integrations/v1/files", 16 << 20, 1 << 20
	r := newReceiving(t, nil)
	// Only a program that can send may upload.
	if _, err := r.integrations.SetGrant(context.Background(), r.id, integrations.GrantInput{SourceID: r.source, AllChats: true,
		Capabilities: []integrations.Capability{integrations.EventsMessages, integrations.SendReply}}, integrations.WithCode); err != nil {
		t.Fatal(err)
	}
	post := func(path, key string, size int) (*httptest.ResponseRecorder, int) {
		body := &counted{r: bytes.NewReader(make([]byte, size))}
		req := httptest.NewRequest(http.MethodPost, path, body)
		req.RemoteAddr = programAddr
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec, body.n
	}
	if rec, _ := post(filesPath, r.key, limit); rec.Code != http.StatusCreated {
		t.Errorf("16 MiB: %d %s", rec.Code, rec.Body)
	}
	rec, read := post(filesPath, r.key, limit+1024)
	wantJSONError(t, "over 16 MiB", rec, http.StatusRequestEntityTooLarge)
	if read > limit+1024 {
		t.Errorf("read %d bytes", read)
	}

	rec, read = post(filesPath, "fidus_int_wrong", limit)
	wantJSONError(t, "a wrong key", rec, http.StatusUnauthorized)
	if read != 0 {
		t.Errorf("a wrong key: %d bytes read", read)
	}

	// Every other path keeps the limit it had.
	for _, path := range []string{
		"/integrations/v1/messages", "/integrations/v1/events/poll", filesPath + "/", filesPath + "/file_x", "/api/auth/login",
	} {
		if _, read := post(path, r.key, 4*usual); read > usual+1 {
			t.Errorf("%s: %d bytes read", path, read)
		}
	}

	// A file from a slow link takes longer than the server gives the rest of the requests.
	server := httptest.NewUnstartedServer(r.h)
	server.Config.ReadTimeout, server.Config.WriteTimeout = 300*time.Millisecond, 300*time.Millisecond
	server.Start()
	defer server.Close()
	body, write := io.Pipe()
	go func() {
		_, _ = write.Write([]byte("the "))
		time.Sleep(600 * time.Millisecond)
		_, _ = write.Write([]byte("file"))
		write.Close()
	}()
	req, err := http.NewRequest(http.MethodPost, server.URL+filesPath+"?name=a.txt", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer "+r.key)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("the server cut the upload: %v", err)
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusCreated || !bytes.Contains(answer, []byte(`"size":8`)) {
		t.Errorf("%d %s %v", res.StatusCode, answer, err)
	}
}
