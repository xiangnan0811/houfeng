package telemetry

import "math"

// Endpoints preserve continuity. Spend the remaining budget on the real
// observations least well represented by their neighbours, across all metrics.
// A fixed budget bounds work by seven scans regardless of noise or burst count.
const maxPoints = 8

type signal struct {
	key             string
	floor, relative float64
}

var signals = [...]signal{
	{"cpu_usage_pct", 5, .15}, {"cpu_iowait_pct", 3, .15}, {"cpu_steal_pct", 3, .15},
	{"mem_used_pct", 3, .04}, {"mem_available_bytes", 128 << 20, .1},
	{"disk_used_pct", .25, .003}, {"disk_busy_pct", 10, .2},
	{"disk_await_ms", 1, .15}, {"disk_queue_depth", .1, .15},
	{"io_psi_some_pct", 1, .15}, {"io_psi_full_pct", 1, .15},
	{"net_in_bytes_per_sec", 128 << 10, .25}, {"net_out_bytes_per_sec", 128 << 10, .25},
	{"disk_read_bytes_per_sec", 1 << 20, .25}, {"disk_write_bytes_per_sec", 1 << 20, .25},
}

func selectPoints(rows []Sample) []Sample {
	if len(rows) == 0 {
		return nil
	}
	if len(rows) == 1 {
		return []Sample{rows[0]}
	}
	var idx [maxPoints]int
	idx[1] = len(rows) - 1
	n := 2
	// A large allocation often spans several consecutive writes. Interpolation
	// sees a smooth ramp and otherwise drops both sides of the individual steps.
	// Keep the largest jumps first, still within the shared point budget.
	for n < maxPoints && n < len(rows) {
		position, edge, largest := 0, 0, 1.0
		for j := 1; j < n; j++ {
			lo, hi := idx[j-1], idx[j]
			if hi-lo == 1 {
				continue
			}
			for i := lo + 1; i <= hi; i++ {
				a, left := rows[i-1].Values["disk_used_pct"]
				b, right := rows[i].Values["disk_used_pct"]
				if jump := math.Abs(b - a); left && right && jump > largest {
					position, edge, largest = j, i, jump
				}
			}
		}
		if position == 0 {
			break
		}
		for _, i := range []int{edge - 1, edge} {
			if n == maxPoints || idx[position-1] == i || idx[position] == i {
				continue
			}
			copy(idx[position+1:n+1], idx[position:n])
			idx[position] = i
			n++
			position++
		}
	}
	for n < maxPoints && n < len(rows) {
		best, position, score := 0, 0, 1.0
		for j := 1; j < n; j++ {
			lo, hi := idx[j-1], idx[j]
			if hi-lo < 2 {
				continue
			}
			a, b := rows[lo], rows[hi]
			span := b.At.Sub(a.At)
			for i := lo + 1; i < hi; i++ {
				f := 0.5
				if span > 0 {
					f = float64(rows[i].At.Sub(a.At)) / float64(span)
				}
				for _, s := range signals {
					v, ok := rows[i].Values[s.key]
					if !ok {
						continue
					}
					x, left := a.Values[s.key]
					y, right := b.Values[s.key]
					// Never fill a missing metric with zero. A real reading
					// between two unknowns merits a representative snapshot.
					weight := 2.0
					if left || right {
						if !left {
							x = y
						}
						if !right {
							y = x
						}
						estimate := x + (y-x)*f
						// Compare with the local baseline. Normalizing by the peak
						// itself would give a tiny trough between two CPU spikes
						// higher priority than a simultaneous large transfer.
						weight = math.Abs(v-estimate) / max(s.floor, math.Abs(estimate)*s.relative)
					}
					if weight > score {
						best, position, score = i, j, weight
					}
				}
			}
		}
		if best == 0 {
			break
		}
		copy(idx[position+1:n+1], idx[position:n])
		idx[position] = best
		n++
	}
	out := make([]Sample, n)
	for i, j := range idx[:n] {
		out[i] = rows[j]
	}
	return out
}
