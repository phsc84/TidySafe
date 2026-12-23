//go:build !race

package pipeline

// raceEnabled: the race detector makes everything several times slower.
const raceEnabled = false
