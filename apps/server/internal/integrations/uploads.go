package integrations

import (
	"errors"
	"time"
)

// Files to be sent wait in memory only, so that nothing of the owner's lies on disk.
// MaxFileBytes is the largest file a program can download or upload.
const MaxFileBytes = 16 << 20

const (
	maxWaiting = 2
	maxHeld    = 64 << 20
	// maxHeldEach keeps one integration from using up the room of all of them.
	maxHeldEach = 32 << 20
	uploadFor   = 10 * time.Minute
)

// ErrUploads says there is no room for another file now.
var ErrUploads = errors.New("integrations: too many files are waiting")

type Upload struct {
	ID        string
	Size      int64
	ExpiresAt time.Time
}

type upload struct {
	integrationID int64
	mime, name    string
	data          []byte
	expires       time.Time
}

// Upload holds a file until the integration sends it, once, within ten minutes.
func (o *Outbox) Upload(integrationID int64, mime, name string, data []byte) (Upload, error) {
	switch {
	case len(data) == 0:
		return Upload{}, InputError{"The file is empty"}
	case len(data) > MaxFileBytes:
		return Upload{}, InputError{"The file is larger than 16 MiB"}
	// The owner reads the name of a file before saying yes to it.
	case misleading(name):
		return Upload{}, InputError{"The file name has control or invisible characters"}
	}
	id, err := newID("file_")
	if err != nil {
		return Upload{}, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expire()
	waiting := 0
	for _, u := range o.uploads {
		if u.integrationID == integrationID {
			waiting++
		}
	}
	// Both counts include the files of messages that wait, for the owner or for their turn to go out. Every file
	// comes in here, so a send that takes one adds nothing to them.
	size := int64(len(data))
	if waiting >= maxWaiting || o.held+size > maxHeld || o.heldBy[integrationID]+size > maxHeldEach {
		return Upload{}, ErrUploads
	}
	u := upload{integrationID: integrationID, mime: mime, name: name, data: data, expires: o.now().Add(uploadFor)}
	o.uploads[id] = u
	o.held += size
	o.heldBy[integrationID] += size
	return Upload{ID: id, Size: int64(len(data)), ExpiresAt: u.expires}, nil
}

// expire forgets the files nobody sent in time; the caller holds mu.
func (o *Outbox) expire() {
	at := o.now()
	for id, u := range o.uploads {
		if !u.expires.After(at) {
			o.forget(id)
		}
	}
}

// forget drops a waiting file; the caller holds mu.
func (o *Outbox) forget(id string) {
	o.give(o.uploads[id].integrationID, int64(len(o.uploads[id].data)))
	delete(o.uploads, id)
}

// give returns the room of files that are no longer held; the caller holds mu.
func (o *Outbox) give(integrationID, bytes int64) {
	o.held -= bytes
	if o.heldBy[integrationID] -= bytes; o.heldBy[integrationID] == 0 {
		delete(o.heldBy, integrationID)
	}
}

// dropUploads forgets the waiting files of an integration that stops, or of all with 0.
func (o *Outbox) dropUploads(integrationID int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for id, u := range o.uploads {
		if integrationID == 0 || u.integrationID == integrationID {
			o.forget(id)
		}
	}
}

// waitingFile says whether the integration has this file waiting.
func (o *Outbox) waitingFile(integrationID int64, id string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.expire()
	u, ok := o.uploads[id]
	return ok && u.integrationID == integrationID
}

// claimFiles takes the files out of the waiting ones. Their bytes stay counted until release.
func (o *Outbox) claimFiles(integrationID int64, ids ...string) ([]upload, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]upload, len(ids))
	for n, id := range ids {
		u, ok := o.uploads[id]
		if !ok || u.integrationID != integrationID {
			return nil, ErrNotFound
		}
		out[n] = u
	}
	for _, id := range ids {
		delete(o.uploads, id)
	}
	return out, nil
}

// release is give for a caller that does not hold mu.
func (o *Outbox) release(integrationID, bytes int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.give(integrationID, bytes)
}
