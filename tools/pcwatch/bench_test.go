package main

import "testing"

func bench(b *testing.B, f func(c *collector)) {
	c := newCollector()
	c.fast(&Sample{})
	b.ReportAllocs()
	for b.Loop() {
		f(c)
	}
}
func BenchmarkFast(b *testing.B) { bench(b, func(c *collector) { c.fast(&Sample{}) }) }
func BenchmarkGPU(b *testing.B)  { bench(b, func(c *collector) { c.gpu() }) }
func BenchmarkIO(b *testing.B)   { bench(b, func(c *collector) { c.io() }) }
func BenchmarkMid(b *testing.B)  { bench(b, func(c *collector) { c.mid() }) }
func BenchmarkFans(b *testing.B) {
	bench(b, func(c *collector) {
		for _, f := range c.fans {
			readNum(f)
		}
	})
}
func BenchmarkModel(b *testing.B) { bench(b, func(c *collector) { c.model() }) }
func BenchmarkSlow(b *testing.B)  { bench(b, func(c *collector) { c.slow() }) }
