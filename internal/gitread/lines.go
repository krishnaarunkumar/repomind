package gitread

import "bytes"

// Hunk is a changed place. Old and New are line numbers, counted from 1, and
// the counts say how many lines were there and are there now. When nothing is
// there now, the text was removed after line New.
type Hunk struct {
	Old, OldCount, New, NewCount int
}

const maxEdits = 4000

// Lines compares two texts line by line. Windows line ends make no difference.
// Two very different texts give one large hunk.
func Lines(old, now []byte) []Hunk {
	a, b := split(old), split(now)
	start := 0
	for start < len(a) && start < len(b) && bytes.Equal(a[start], b[start]) {
		start++
	}
	end := 0
	for end < len(a)-start && end < len(b)-start && bytes.Equal(a[len(a)-1-end], b[len(b)-1-end]) {
		end++
	}
	a, b = a[start:len(a)-end], b[start:len(b)-end]
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	hunk := func(i, n, j, m int) Hunk {
		h := Hunk{Old: start + i + 1, OldCount: n, New: start + j + 1, NewCount: m}
		if m == 0 {
			h.New--
		}
		if n == 0 {
			h.Old--
		}
		return h
	}
	pairs, ok := common(a, b)
	if !ok {
		return []Hunk{hunk(0, len(a), 0, len(b))}
	}
	var out []Hunk
	i, j := 0, 0
	for _, p := range append(pairs, [2]int{len(a), len(b)}) {
		if p[0] > i || p[1] > j {
			out = append(out, hunk(i, p[0]-i, j, p[1]-j))
		}
		i, j = p[0]+1, p[1]+1
	}
	return out
}

func split(text []byte) [][]byte {
	if len(text) == 0 {
		return nil
	}
	lines := bytes.Split(bytes.TrimSuffix(text, []byte("\n")), []byte("\n"))
	for i := range lines {
		lines[i] = bytes.TrimSuffix(lines[i], []byte("\r"))
	}
	return lines
}

// common finds the lines that both texts keep, by Myers' algorithm.
func common(a, b [][]byte) ([][2]int, bool) {
	n, m := len(a), len(b)
	limit := min(n+m, maxEdits)
	v := make([]int, 2*limit+3)
	mid := limit + 1
	var trace [][]int
	for d := 0; d <= limit; d++ {
		trace = append(trace, append([]int(nil), v[mid-d:mid+d+1]...))
		for k := -d; k <= d; k += 2 {
			x := 0
			if k == -d || k != d && v[mid+k-1] < v[mid+k+1] {
				x = v[mid+k+1]
			} else {
				x = v[mid+k-1] + 1
			}
			for x < n && x-k < m && bytes.Equal(a[x], b[x-k]) {
				x++
			}
			v[mid+k] = x
			if x >= n && x-k >= m {
				return backtrack(trace, d, n, m), true
			}
		}
		if len(trace)*(d+1) > 16<<20 {
			break
		}
	}
	return nil, false
}

func backtrack(trace [][]int, d, x, y int) [][2]int {
	var out [][2]int
	for ; d >= 0; d-- {
		v := trace[d] // Holds diagonals -d to d, as they were before step d.
		get := func(k int) int {
			if k < -d || k > d {
				return -1
			}
			return v[k+d]
		}
		k := x - y
		var before int
		if k == -d || k != d && get(k-1) < get(k+1) {
			before = k + 1
		} else {
			before = k - 1
		}
		px := 0
		if d > 0 {
			px = get(before)
		}
		py := px - before
		if d == 0 {
			px, py = 0, 0
		}
		for x > px && y > py {
			x, y = x-1, y-1
			out = append(out, [2]int{x, y})
		}
		x, y = px, py
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
