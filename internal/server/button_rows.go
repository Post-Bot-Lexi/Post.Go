package server

import (
	"strconv"
	"strings"
)

// Keep original order and widths through the selected row. Reflow only
// subsequent buttons, including any that no longer fit in that row.
func buttonWidths(sizes []int, total int) []int {
	out := make([]int, 0, len(sizes))
	for total > 0 {
		n := 1
		if len(sizes) > 0 {
			n = max(1, min(sizes[0], total, 8))
			sizes = sizes[1:]
		}
		out = append(out, n)
		total -= n
	}
	return out
}

func rowLabel(n int) string {
	if n == 1 {
		return "1 Button"
	}
	return strconv.Itoa(n) + " Buttons"
}

func rowControls(action string, sizes []int, total int, btn func(string, string) M) (string, [][]M, []int) {
	sizes = buttonWidths(sizes, total)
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
					update = append(sizes[:i:i], buttonWidths(sizes[i:], total)...)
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
	return body, append(rows, []M{back}), update
}
