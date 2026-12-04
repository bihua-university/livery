package geo

import (
	"runtime"
	"testing"
)

var benchNames = []string{
	"🇭🇰 香港 03 IPLC", "🇯🇵 日本东京 01", "JP-Tokyo-02", "美国 圣何塞 03", "US Los Angeles 01",
	"us-west-2", "上海-东京 IPLC", "Relay-7 专线", "剩余流量：100 GB", "DE Frankfurt 01 | x1.5 | Premium",
}

func BenchmarkInfer(b *testing.B) {
	gazetteer()
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		Infer(benchNames[i%len(benchNames)])
	}
}

// BenchmarkLandDots lays out the land of a map of the whole inhabited world, as the exit map's
// page draws it in a window of the default size.
func BenchmarkLandDots(b *testing.B) {
	v := Bounds([]Point{{Lat: 31.2, Lon: 121.5}, {Lat: 50.1, Lon: 8.7}, {Lat: 34.1, Lon: -118.2}}).Shaped(1.1)
	dots := 0
	b.ReportAllocs()
	for b.Loop() {
		dots = 0
		v.LandDots(650, 590, 7, func(x, y float64) { dots++ })
	}
	b.ReportMetric(float64(dots), "dots")
}

func BenchmarkGazetteerBuild(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		buildAtlas()
	}
}

// TestGazetteerStaysSmall guards what the index holds on the heap once built: it is kept for as
// long as a map shows.
func TestGazetteerStaysSmall(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	a := buildAtlas()
	runtime.GC()
	runtime.ReadMemStats(&after)
	live := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("the index holds %d KB: %d entries, %d names in Chinese, %d first words", live/1024, len(a.entries), len(a.han), len(a.words))
	if live > 256<<10 {
		t.Fatalf("the index holds %d KB, want under 256", live/1024)
	}
	runtime.KeepAlive(a)
}
