package main

import "testing"

func TestSayVolumeIsScopedToOneUtterance(t *testing.T) {
	dir := t.TempDir()
	initial := 37
	if _, _, err := updateCategoryVolume(dir, "volume_set", "speech", &initial); err != nil {
		t.Fatal(err)
	}
	for _, value := range []int{-1, 0, 32, 100, 101} {
		got, err := sayVolume(dir, &value)
		if value < 0 || value > 100 {
			if err == nil {
				t.Fatalf("accepted %d", value)
			}
		} else if err != nil || got != value {
			t.Fatalf("volume=%d got %d %v", value, got, err)
		}
		if got, err = sayVolume(dir, nil); err != nil || got != initial {
			t.Fatalf("persistent volume changed: %d %v", got, err)
		}
	}
}
