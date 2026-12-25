package main

import (
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/daoquanglinh2007/cf-coach/api/internal/codeforces"
)

var handleRe = regexp.MustCompile(`^[a-z0-9_.-]{1,24}$`)

func bandOf(rating int) int {
	switch {
	case rating < 1000:
		return 0
	case rating >= 3000:
		return 3000
	default:
		return rating / 200 * 200
	}
}

func sample(users []codeforces.User, perBand int, seed uint64) (chosen map[int][]string, available map[int]int) {
	byBand := make(map[int][]string)
	seen := make(map[string]bool)
	for _, u := range users {
		if u.Rating == nil {
			continue
		}
		h := strings.ToLower(u.Handle)
		if !handleRe.MatchString(h) || seen[h] {
			continue
		}
		seen[h] = true
		b := bandOf(*u.Rating)
		byBand[b] = append(byBand[b], h)
	}

	r := rand.New(rand.NewPCG(seed, seed))
	chosen = make(map[int][]string, len(byBand))
	available = make(map[int]int, len(byBand))
	for _, b := range slices.Sorted(maps.Keys(byBand)) {
		hs := byBand[b]
		slices.Sort(hs)
		r.Shuffle(len(hs), func(i, j int) { hs[i], hs[j] = hs[j], hs[i] })

		available[b] = len(hs)
		chosen[b] = hs[:min(perBand, len(hs))]
	}
	return chosen, available
}

func flatten(chosen map[int][]string) []string {
	var all []string
	for _, b := range slices.Sorted(maps.Keys(chosen)) {
		all = append(all, chosen[b]...)
	}
	return all
}

func bandLabel(b int) string {
	switch b {
	case 0:
		return "<1000"
	case 3000:
		return "3000+"
	default:
		return strconv.Itoa(b) + "-" + strconv.Itoa(b+199)
	}
}
