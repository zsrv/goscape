//go:build !unix

package main

// limitMemory caps this process's address space where the system can.
func limitMemory(uint64) {}
