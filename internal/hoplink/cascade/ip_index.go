package cascade

import "net/netip"

const ipTerminal = ^uint32(0)

type ipNode struct{ child [2]uint32 }

// Flat nodes use 8 bytes each and contain no GC-scanned pointers.
// Zero is absent; ipTerminal denotes a prefix covering the remaining subtree.
type ipIndex struct {
	v4, v6 uint32
	nodes  []ipNode
}

func (x *ipIndex) add(p netip.Prefix) {
	a, bits := p.Addr(), p.Bits()
	if a.Is4In6() && bits >= 96 {
		a = a.Unmap()
		bits -= 96
	}
	root := &x.v6
	offset := 0
	if a.Is4() {
		root = &x.v4
		offset = 96
	}
	data := a.As16()
	// Keep indices, never pointers into nodes across append reallocations.
	current := *root
	parent := uint32(0)
	side := byte(0)
	for i := 0; ; i++ {
		if current == ipTerminal {
			return
		}
		if i == bits {
			if parent == 0 {
				*root = ipTerminal
			} else {
				x.nodes[parent-1].child[side] = ipTerminal
			}
			return
		}
		if current == 0 {
			x.nodes = append(x.nodes, ipNode{})
			current = uint32(len(x.nodes))
			if parent == 0 {
				*root = current
			} else {
				x.nodes[parent-1].child[side] = current
			}
		}
		side = (data[(offset+i)/8] >> (7 - (offset+i)%8)) & 1
		parent = current
		current = x.nodes[current-1].child[side]
	}
}
func (x ipIndex) contains(a netip.Addr) bool {
	if !a.IsValid() {
		return false
	}
	a = a.Unmap()
	current, offset, bits := x.v6, 0, 128
	if a.Is4() {
		current, offset, bits = x.v4, 96, 32
	}
	data := a.As16()
	for i := 0; current != 0; i++ {
		if current == ipTerminal {
			return true
		}
		if i == bits {
			return false
		}
		side := (data[(offset+i)/8] >> (7 - (offset+i)%8)) & 1
		current = x.nodes[current-1].child[side]
	}
	return false
}
func (x *ipIndex) compact() {
	old := x.nodes
	var count func(uint32) int
	count = func(n uint32) int {
		if n == 0 || n == ipTerminal {
			return 0
		}
		return 1 + count(old[n-1].child[0]) + count(old[n-1].child[1])
	}
	nodes := make([]ipNode, 0, count(x.v4)+count(x.v6))
	var copyNode func(uint32) uint32
	copyNode = func(n uint32) uint32 {
		if n == 0 || n == ipTerminal {
			return n
		}
		nodes = append(nodes, ipNode{})
		next := uint32(len(nodes))
		a, b := copyNode(old[n-1].child[0]), copyNode(old[n-1].child[1])
		nodes[next-1].child = [2]uint32{a, b}
		return next
	}
	x.v4, x.v6 = copyNode(x.v4), copyNode(x.v6)
	x.nodes = nodes
}
func (m Matcher) matchIP(a netip.Addr) bool { return m.ipIndex.contains(a) }
func (m Matcher) hasIPRules() bool          { return m.ipIndex.v4 != 0 || m.ipIndex.v6 != 0 }
