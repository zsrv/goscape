package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// names resolves content names to ids from the reference content's
// pack/<kind>.pack files ("<id>=<name>" per line), so scenarios say
// "inventory:inv" and "bronze_axe" instead of magic numbers.
type names struct {
	dir   string
	cache map[string]map[string]int
	rev   map[string]map[int]string
}

// name is the reverse lookup, for transcripts.
func (n *names) name(kind string, id int) string {
	n.load(kind)
	if nm, ok := n.rev[kind][id]; ok {
		return nm
	}
	return strconv.Itoa(id)
}

func (n *names) load(kind string) map[string]int {
	if n.cache == nil {
		n.cache = map[string]map[string]int{}
		n.rev = map[string]map[int]string{}
	}
	if m, ok := n.cache[kind]; ok {
		return m
	}
	m := map[string]int{}
	r := map[int]string{}
	f, err := os.Open(filepath.Join(n.dir, "pack", kind+".pack"))
	if err != nil {
		panic(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		id, nm, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v, err := strconv.Atoi(id)
		if err != nil {
			continue
		}
		m[nm] = v
		r[v] = nm
	}
	n.cache[kind] = m
	n.rev[kind] = r
	return m
}

func (n *names) id(kind, name string) int {
	v, ok := n.load(kind)[name]
	if !ok {
		panic(fmt.Sprintf("no %s named %q in the content pack", kind, name))
	}
	return v
}

// has reports whether the content pack has an entry of that name.
func (n *names) has(kind, name string) bool {
	_, ok := n.load(kind)[name]
	return ok
}
