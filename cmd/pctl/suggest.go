package main

import (
	"sort"
	"strings"
)

const (
	maxSuggestionDistance = 2
	maxSuggestions        = 3
)

// suggest returns the candidates closest to word, nearest first and then
// alphabetical, so typos in names can be answered with "did you mean".
func suggest(word string, candidates []string) []string {
	word = strings.ToLower(word)
	type scored struct {
		name     string
		distance int
	}
	var near []scored
	for _, candidate := range candidates {
		if distance := levenshtein(word, candidate); distance <= maxSuggestionDistance {
			near = append(near, scored{candidate, distance})
		}
	}
	sort.Slice(near, func(i, j int) bool {
		if near[i].distance != near[j].distance {
			return near[i].distance < near[j].distance
		}
		return near[i].name < near[j].name
	})
	names := []string{}
	for _, entry := range near {
		if len(names) == maxSuggestions {
			break
		}
		names = append(names, entry.name)
	}
	return names
}

func levenshtein(left, right string) int {
	leftRunes, rightRunes := []rune(left), []rune(right)
	previous := make([]int, len(rightRunes)+1)
	for column := range previous {
		previous[column] = column
	}
	for row := 1; row <= len(leftRunes); row++ {
		current := make([]int, len(rightRunes)+1)
		current[0] = row
		for column := 1; column <= len(rightRunes); column++ {
			substitution := previous[column-1]
			if leftRunes[row-1] != rightRunes[column-1] {
				substitution++
			}
			current[column] = min(substitution, previous[column]+1, current[column-1]+1)
		}
		previous = current
	}
	return previous[len(rightRunes)]
}
