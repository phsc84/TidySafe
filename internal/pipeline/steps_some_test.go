//go:build !faultinject

package pipeline

// maxSteps is at how many steps of an operation the index fails in a normal test run, spread evenly.
const maxSteps = 8
