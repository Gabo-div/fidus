package auth

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func fillSlots(s *Service) func() {
	for i := 0; i < cap(s.slots); i++ {
		s.slots <- struct{}{}
	}
	return func() {
		for i := 0; i < cap(s.slots); i++ {
			<-s.slots
		}
	}
}

func TestAtMostTwoPasswordChecksRunAtOnce(t *testing.T) {
	s, _, _ := setup(t)
	if cap(s.slots) != 2 {
		t.Fatalf("password check slots: %d", cap(s.slots))
	}
	release := fillSlots(s)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.Login(ctx, "owner", password, "000000"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("login while every slot is busy and the request gives up: %v", err)
	}
	s.verifyWait = 10 * time.Millisecond
	if _, err := s.Login(context.Background(), "owner", password, "000000"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("login while every slot stays busy: %v", err)
	}

	release()
	if _, err := s.Login(context.Background(), "owner", "wrong password", "000000"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("login with a free slot: %v", err)
	}
	if len(s.slots) != 0 {
		t.Fatalf("slot not released: %d", len(s.slots))
	}
}

func TestPasswordCheckWithoutOwnerAlsoNeedsASlot(t *testing.T) {
	s, _ := newService(t)
	fillSlots(s)
	s.verifyWait = 10 * time.Millisecond
	if _, err := s.Login(context.Background(), "owner", password, "000000"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("login without owner while every slot is busy: %v", err)
	}
}

func TestLimiterCapsFailuresAcrossAllClients(t *testing.T) {
	clock := testutil.NewClock()
	l := NewLimiter(5, time.Minute, clock.Now)
	for i := 0; i < globalFailuresPerMinute-1; i++ {
		l.Fail()
	}
	if !l.Allow("9.9.9.9") {
		t.Fatal("blocked below the global cap")
	}
	l.Fail()
	if l.Allow("8.8.8.8") {
		t.Fatal("a fresh client was allowed after the global cap of failures")
	}
	clock.Advance(time.Minute)
	if !l.Allow("8.8.8.8") {
		t.Fatal("global cap did not refill")
	}
}

func TestLimiterKeepsABoundedNumberOfClients(t *testing.T) {
	clock := testutil.NewClock()
	l := NewLimiter(5, time.Minute, clock.Now)
	for i := 0; i < maxLimiterEntries; i++ {
		l.Allow("10.0." + strconv.Itoa(i/256) + "." + strconv.Itoa(i%256))
	}
	clock.Advance(time.Second)
	for i := 0; i < 5; i++ {
		l.Allow("recent")
	}
	for i := 0; i < 100; i++ {
		l.Allow("new-" + strconv.Itoa(i))
	}
	if len(l.entries) > maxLimiterEntries {
		t.Fatalf("entries: %d, max %d", len(l.entries), maxLimiterEntries)
	}
	if l.Allow("recent") {
		t.Fatal("the most recent client lost its throttle instead of the oldest one")
	}
}

func TestLimiterGroupsIPv6ClientsByTheir64(t *testing.T) {
	clock := testutil.NewClock()
	l := NewLimiter(5, time.Minute, clock.Now)
	for i := 0; i < 5; i++ {
		l.Allow("2001:db8:1:2::1")
	}
	if l.Allow("2001:db8:1:2:ffff:ffff:ffff:9") {
		t.Fatal("another address in the same /64 was allowed")
	}
	if !l.Allow("2001:db8:1:3::1") {
		t.Fatal("another /64 was blocked")
	}
	if !l.Allow("1.2.3.4") {
		t.Fatal("an IPv4 client was blocked")
	}
}

func TestAMemberKeepsItsOwnBudgetWhenTheSharedCapIsSpent(t *testing.T) {
	clock := testutil.NewClock()
	l := NewLimiter(5, time.Minute, clock.Now)
	for i := 0; i < globalFailuresPerMinute; i++ {
		l.Fail()
	}
	if l.Allow("8.8.8.8") {
		t.Fatal("an anonymous client was allowed after the shared cap")
	}
	for i := 0; i < 5; i++ {
		if !l.AllowMember("owner@example.com") {
			t.Fatalf("a member was refused on attempt %d", i+1)
		}
	}
	if l.AllowMember("owner@example.com") {
		t.Fatal("a member still has its own per-client limit")
	}
}
