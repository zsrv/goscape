package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/objtype"
)

// itemList is what `items` writes.
type itemList struct {
	Revision int    `json:"revision"`
	Items    []item `json:"items"`
}

// item is one obj of the cache.
type item struct {
	ID int `json:"id"`
	// Name is what players see, and is missing for an obj that has none.
	Name string `json:"name,omitzero"`
	// DebugName is the obj's name in the content.
	DebugName string `json:"debugName,omitzero"`
	Cost      int    `json:"cost"`
	Tradeable bool   `json:"tradeable"`
	Members   bool   `json:"members"`
	Stackable bool   `json:"stackable"`
}

// runItems writes the items of a packed cache as JSON, for software that has
// to know what an item id means without reading the cache itself.
func runItems(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("items", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cacheDir := fs.String("cache", "", "Directory of the packed cache, the one the server reads (required).")
	out := fs.String("out", "", "File to write to (default: standard output).")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *cacheDir == "" {
		fmt.Fprintln(stderr, "items: --cache is required")
		return 2
	}

	ptc, err := objtype.LoadParamTypes(*cacheDir)
	if err != nil {
		fmt.Fprintf(stderr, "items: load the params of %s: %v\n", *cacheDir, err)
		return 1
	}
	// As a members' world has them: a free world makes every members' item
	// untradeable when it loads them.
	otc, err := objtype.LoadObjTypes(*cacheDir, ptc, true)
	if err != nil {
		fmt.Fprintf(stderr, "items: load the objs of %s: %v\n", *cacheDir, err)
		return 1
	}
	if err := writeJSON(*out, stdout, itemsOf(otc)); err != nil {
		fmt.Fprintf(stderr, "items: %v\n", err)
		return 1
	}
	return 0
}

// itemsOf lists the objs of otc in the order of their ids.
func itemsOf(otc *objtype.ObjTypeConfigs) itemList {
	l := itemList{Revision: revision.Expected, Items: make([]item, 0, len(otc.Configs))}
	for _, o := range otc.Configs {
		if o == nil {
			continue
		}
		l.Items = append(l.Items, item{
			ID:        o.ID,
			Name:      o.Name,
			DebugName: o.DebugName,
			Cost:      o.Cost,
			Tradeable: o.Tradeable,
			Members:   o.Members,
			Stackable: o.Stackable,
		})
	}
	return l
}
