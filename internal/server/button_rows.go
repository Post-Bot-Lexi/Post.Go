package server

import (
	"strconv"
	"strings"
)

// Only a confirmed final row unlocks the next row. Unassigned buttons
// remain visible as single-button rows in preview and delivery.
func syncRows(sizes []int, explicit []bool, total int) ([]int, []bool) {
	var out []int
	var flags []bool
	for i, n := range sizes {
		if total <= 0 {
			break
		}
		n = max(1, min(n, 5, total))
		out = append(out, n)
		flags = append(flags, explicit == nil || i < len(explicit) && explicit[i])
		total -= n
	}
	if total > 0 && (len(out) == 0 || flags[len(flags)-1]) {
		out = append(out, 1)
		flags = append(flags, false)
	}
	return out, flags
}

func selectedRows(n int) []bool {
	flags := make([]bool, n)
	for i := range flags {
		flags[i] = true
	}
	return flags
}

func rowLabel(n int) string {
	if n == 1 {
		return "1 Button"
	}
	return strconv.Itoa(n) + " Buttons"
}

func rowControls(action string, sizes []int, explicit []bool, total int, btn func(string, string) M) (string, [][]M, []int, []bool) {
	count := total
	sizes, explicit = syncRows(sizes, explicit, total)
	rows := [][]M{}
	parent := "main"
	body := "Select a row."
	var update []int
	parts := strings.Split(action, "-")
	if len(parts) == 2 || len(parts) == 3 {
		i, err := strconv.Atoi(parts[1])
		if err == nil && i >= 0 && i < len(sizes) {
			parent = "rows"
			for _, width := range sizes[:i] {
				total -= width
			}
			if len(parts) == 3 {
				n, err := strconv.Atoi(parts[2])
				if err == nil && n > 0 && n <= min(total, 5) {
					sizes[i] = n
					explicit[i] = true
					update, explicit = syncRows(sizes, explicit, count)
				}
			}
			body = "Current: " + rowLabel(sizes[i]) + ". Choose the layout for row " + strconv.Itoa(i+1) + "."
			for n := 1; n <= min(total, 5); n++ {
				rows = append(rows, []M{btn(rowLabel(n), "row-"+strconv.Itoa(i)+"-"+strconv.Itoa(n))})
			}
		}
	}
	if parent == "main" {
		for i, n := range sizes {
			rows = append(rows, []M{btn("Row "+strconv.Itoa(i+1)+" • "+rowLabel(n), "row-"+strconv.Itoa(i))})
		}
	}
	back := btn("Back", parent)
	back["style"] = "primary"
	return body, append(rows, []M{back}), update, explicit
}
