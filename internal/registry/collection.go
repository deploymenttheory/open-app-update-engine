package registry

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

var errCollection = errors.New("invalid product collection")

func invalid(id ProductID, field string) error {
	return fmt.Errorf("%w: %s: %s", errCollection, id, field)
}

// CheckCollection checks the complete tree before any CLI selection is applied.
func CheckCollection(products, history []Product, grouping map[string]string) error {
	byID := make(map[ProductID]Product, len(products))
	for _, p := range products {
		if _, found := byID[p.ID]; found {
			return invalid(p.ID, "duplicate id")
		}
		byID[p.ID] = p
	}
	for _, prior := range history {
		now, present := byID[prior.ID]
		if !present {
			continue
		}
		if prior.Lifecycle == "moved" && (now.MovedTo == nil || *now.MovedTo != *prior.MovedTo) {
			return invalid(now.ID, "reserved moved id")
		}
		if prior.Lifecycle == "discontinued" && now.Lifecycle == "active" {
			return invalid(now.ID, "reserved discontinued id")
		}
	}
	if err := checkGraph(byID); err != nil {
		return err
	}
	for i, p := range products {
		if p.Platforms == nil {
			continue
		}
		if p.Platforms.Macos != nil && p.Platforms.Windows != nil &&
			strings.TrimSpace(grouping[string(p.ID)]) == "" {
			return invalid(p.ID, "missing grouping evidence in profile")
		}
		if err := checkChannels(p); err != nil {
			return err
		}
		for _, other := range products[:i] {
			if other.Platforms != nil {
				if err := checkOverlap(other, p); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func checkGraph(products map[ProductID]Product) error {
	visiting, done := map[ProductID]bool{}, map[ProductID]bool{}
	var visit func(ProductID) error
	visit = func(id ProductID) error {
		if visiting[id] {
			return invalid(id, "member or moved_to cycle")
		}
		if done[id] {
			return nil
		}
		visiting[id] = true
		p := products[id]
		children := slices.Clone(p.Members)
		if p.MovedTo != nil {
			if _, present := products[*p.MovedTo]; present {
				children = append(children, *p.MovedTo)
			}
		}
		for _, child := range children {
			if _, ok := products[child]; !ok {
				return invalid(id, "missing member "+string(child))
			}
			if err := visit(child); err != nil {
				return err
			}
		}
		delete(visiting, id)
		done[id] = true
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(products)) {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

func declares(list []Overlap, other ProductID) bool {
	return slices.ContainsFunc(list, func(o Overlap) bool { return o.Product == other })
}

func intersects(a, b []Text) bool {
	return slices.ContainsFunc(a, func(id Text) bool { return slices.Contains(b, id) })
}

func checkOverlap(a, b Product) error {
	if left, right := a.Platforms.Macos, b.Platforms.Macos; left != nil && right != nil {
		x, y := left.Identity, right.Identity
		shared := intersects(x.BundleIDS, y.BundleIDS) || intersects(x.PKGIDS, y.PKGIDS)
		if shared && (!declares(x.Overlaps, b.ID) || !declares(y.Overlaps, a.ID)) {
			return invalid(a.ID, "macos.identity.overlaps must be reciprocal with "+string(b.ID))
		}
	}
	if left, right := a.Platforms.Windows, b.Platforms.Windows; left != nil && right != nil {
		x, y := left.Identity, right.Identity
		if windowsOverlap(x, y) && (!declares(x.Overlaps, b.ID) || !declares(y.Overlaps, a.ID)) {
			return invalid(a.ID, "windows.identity.overlaps must be reciprocal with "+string(b.ID))
		}
	}
	return nil
}

func windowsOverlap(a, b WinIdentity) bool {
	for _, x := range a.ARP {
		for _, y := range b.ARP {
			if x.Publisher != nil && y.Publisher != nil && *x.Publisher != *y.Publisher {
				continue
			}
			if globOverlap(string(x.Name), string(y.Name)) {
				return true
			}
		}
	}
	return intersects(a.UpgradeCodes, b.UpgradeCodes) ||
		intersects(a.MSIXFamilyNames, b.MSIXFamilyNames)
}

// globOverlap tests whether two case-sensitive patterns accept any common
// string. A star can consume the next literal or match the empty string.
func globOverlap(left, right string) bool {
	b := []rune(right)
	// Keep the empty-prefix column separate, with one cell per right rune.
	row := make([]bool, len(b))
	empty, match := true, true
	for j, y := range b {
		match = match && y == '*'
		row[j] = match
	}
	for _, x := range left {
		diagonal := empty
		empty = empty && x == '*'
		match = empty
		for j, y := range b {
			above := row[j]
			if x == '*' || y == '*' {
				match = above || match
			} else {
				match = diagonal && x == y
			}
			row[j] = match
			diagonal = above
		}
	}
	return match
}
