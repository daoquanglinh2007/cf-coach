package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/daoquanglinh2007/cf-coach/api/internal/codeforces"
)

func TestBandOf(t *testing.T) {
	tests := []struct {
		rating int
		want   int
	}{
		{-28, 0}, // real lowest rating in today's list
		{0, 0},
		{999, 0},
		{1000, 1000},
		{1199, 1000},
		{1200, 1200},
		{2198, 2000},
		{2999, 2800},
		{3000, 3000},
		{3429, 3000},
	}
	for _, tt := range tests {
		if got := bandOf(tt.rating); got != tt.want {
			t.Errorf("bandOf(%d) = %d, want %d", tt.rating, got, tt.want)
		}
	}
}

func user(handle string, rating int) codeforces.User {
	return codeforces.User{Handle: handle, Rating: &rating}
}

// manyUsers makes n users in the 1400 band: u0, u1, …
func manyUsers(n int) []codeforces.User {
	us := make([]codeforces.User, n)
	for i := range us {
		us[i] = user(fmt.Sprintf("u%d", i), 1500)
	}
	return us
}

func TestSampleCapsBigBandsAndKeepsSmallOnes(t *testing.T) {
	users := append(manyUsers(10), user("Strong_1", 3100), user("strong_2", 3300))

	chosen, available := sample(users, 3, 1)

	if available[1400] != 10 || len(chosen[1400]) != 3 {
		t.Errorf("band 1400: available %d taken %d, want 10 and 3", available[1400], len(chosen[1400]))
	}
	// Only 2 users in 3000+, fewer than perBand: take them all.
	if available[3000] != 2 || len(chosen[3000]) != 2 {
		t.Errorf("band 3000: available %d taken %d, want 2 and 2", available[3000], len(chosen[3000]))
	}
	if !slices.Contains(chosen[3000], "strong_1") {
		t.Errorf("chosen[3000] = %v, want lowercased strong_1 in it", chosen[3000])
	}
}

func TestSampleSkipsBadUsers(t *testing.T) {
	users := []codeforces.User{
		{Handle: "no_rating"},                // Rating nil
		user("bad handle", 1500),             // fails the users.handle CHECK
		user("Dup", 1500), user("dup", 1500), // same handle twice
	}

	chosen, _ := sample(users, 10, 1)

	got := flatten(chosen)
	if !slices.Equal(got, []string{"dup"}) {
		t.Errorf("handles = %v, want [dup]", got)
	}
}

func TestSampleIsReproducible(t *testing.T) {
	users := manyUsers(100)

	a := flatten(first(sample(users, 10, 42)))
	b := flatten(first(sample(users, 10, 42)))
	if !slices.Equal(a, b) {
		t.Errorf("same seed gave different samples:\n%v\n%v", a, b)
	}

	reversed := slices.Clone(users)
	slices.Reverse(reversed)
	c := flatten(first(sample(reversed, 10, 42)))
	if !slices.Equal(a, c) {
		t.Errorf("input order changed the sample:\n%v\n%v", a, c)
	}

	d := flatten(first(sample(users, 10, 43)))
	if slices.Equal(a, d) {
		t.Errorf("different seeds gave the same sample %v", a)
	}
}

func TestSampleNoDuplicates(t *testing.T) {
	got := flatten(first(sample(manyUsers(500), 50, 7)))
	seen := make(map[string]bool)
	for _, h := range got {
		if seen[h] {
			t.Fatalf("handle %q chosen twice", h)
		}
		seen[h] = true
	}
}

func first(chosen map[int][]string, _ map[int]int) map[int][]string {
	return chosen
}
