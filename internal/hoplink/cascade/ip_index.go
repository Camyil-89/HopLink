package cascade

import "net/netip"

// A binary radix index costs at most 32/128 steps regardless of list size.
type ipNode struct {
	child    [2]*ipNode
	terminal bool
}
type ipIndex struct{ v4, v6 *ipNode }

func (x *ipIndex) add(p netip.Prefix) {
	a := p.Addr()
	bits := p.Bits()
	if a.Is4In6() && bits >= 96 {
		a = a.Unmap()
		bits -= 96
	}
	root := &x.v6
	if a.Is4() {
		root = &x.v4
	}
	if *root == nil {
		*root = &ipNode{}
	}
	n := *root
	data := a.As16()
	offset := 0
	if a.Is4() {
		offset = 96
	}
	for i := 0; i < bits; i++ {
		if n.terminal {
			return
		}
		bit := (data[(offset+i)/8] >> (7 - (offset+i)%8)) & 1
		if n.child[bit] == nil {
			n.child[bit] = &ipNode{}
		}
		n = n.child[bit]
	}
	n.terminal = true
	n.child = [2]*ipNode{}
}
func (x ipIndex) contains(a netip.Addr) bool {
	if !a.IsValid() {
		return false
	}
	a = a.Unmap()
	n := x.v6
	offset, bits := 0, 128
	if a.Is4() {
		n = x.v4
		offset, bits = 96, 32
	}
	data := a.As16()
	for i := 0; n != nil; i++ {
		if n.terminal {
			return true
		}
		if i == bits {
			return false
		}
		bit := (data[(offset+i)/8] >> (7 - (offset+i)%8)) & 1
		n = n.child[bit]
	}
	return false
}
func (m Matcher) matchIP(a netip.Addr) bool { return m.ipIndex.contains(a) }
func (m Matcher) hasIPRules() bool          { return m.ipIndex.v4 != nil || m.ipIndex.v6 != nil }
