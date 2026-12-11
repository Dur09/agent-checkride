package eval

// PassAtK is the unbiased pass@k estimator: given n sampled trials of which c
// passed, the probability that at least one of k randomly chosen trials passes.
// It returns 0 for invalid arguments.
//
// The runner's own gate is simpler and stricter: a case passes when at least
// MinPasses of Trials pass (WithTrials). Use PassAtK for offline analysis of a
// RunResult.
func PassAtK(n, c, k int) float64 {
	if n <= 0 || k <= 0 || k > n || c < 0 || c > n {
		return 0
	}
	if n-c < k {
		return 1
	}
	p := 1.0
	for i := n - c + 1; i <= n; i++ {
		p *= 1 - float64(k)/float64(i)
	}
	return 1 - p
}
