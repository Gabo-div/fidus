package outputs

import (
	"testing"
	"time"
)

var caracas, _ = time.LoadLocation("America/Caracas")

func at(day, hour, min int) time.Time {
	return time.Date(2026, 12, day, hour, min, 0, 0, caracas)
}

func TestDueSlotPicksTheLatestPassedTime(t *testing.T) {
	times := []string{"08:00", "18:00"}
	every := []int{0, 1, 2, 3, 4, 5, 6}
	slot, ok := dueSlot(at(14, 8, 5), caracas, times, every, at(13, 18, 0))
	if !ok || !slot.Equal(at(14, 8, 0)) {
		t.Fatalf("slot %v ok %v", slot, ok)
	}
	if _, ok := dueSlot(at(14, 8, 5), caracas, times, every, at(14, 8, 0)); ok {
		t.Fatal("a slot already sent is not due again")
	}
	if _, ok := dueSlot(at(14, 7, 59), caracas, times, every, at(13, 18, 0)); ok {
		t.Fatal("nothing is due before the next time")
	}
}

func TestDueSlotSkipsStaleSlotsAndOtherDays(t *testing.T) {
	times := []string{"08:00"}
	weekdays := []int{1, 2, 3, 4, 5}
	if _, ok := dueSlot(at(14, 11, 0), caracas, times, weekdays, at(11, 8, 0)); ok {
		t.Fatal("a slot missed by hours while the server was down is skipped")
	}
	// 2026-12-12 is a Saturday.
	if _, ok := dueSlot(at(12, 8, 1), caracas, times, weekdays, at(11, 8, 0)); ok {
		t.Fatal("weekends are off")
	}
	if slot, ok := dueSlot(at(14, 8, 1), caracas, times, weekdays, at(11, 8, 0)); !ok || slot.Weekday() != time.Monday {
		t.Fatalf("monday %v %v", slot, ok)
	}
}

func TestScheduleValidation(t *testing.T) {
	good := [][]string{{"08:00"}, {"00:00", "23:59"}}
	for _, g := range good {
		if err := validSchedule(g, []int{1}); err != nil {
			t.Errorf("%v: %v", g, err)
		}
	}
	bad := []struct {
		times []string
		days  []int
	}{
		{nil, []int{1}}, {[]string{"8:00"}, []int{1}}, {[]string{"24:00"}, []int{1}}, {[]string{"08:60"}, []int{1}},
		{[]string{"08:00", "08:00"}, []int{1}}, {[]string{"08:00"}, nil}, {[]string{"08:00"}, []int{7}},
		{[]string{"01:00", "02:00", "03:00", "04:00", "05:00", "06:00", "07:00", "08:00", "09:00"}, []int{1}},
	}
	for _, b := range bad {
		if err := validSchedule(b.times, b.days); err == nil {
			t.Errorf("%v %v must be rejected", b.times, b.days)
		}
	}
}
