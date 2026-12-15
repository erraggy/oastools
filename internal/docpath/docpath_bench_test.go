package docpath

import "testing"

func BenchmarkPath(b *testing.B) {
	b.Run("PushPopString", func(b *testing.B) {
		b.ReportAllocs()
		var p Path
		p.Grow(8)
		for b.Loop() {
			p.Field("properties")
			p.Key("user")
			p.Child("properties", "address")
			p.At("allOf", 12)
			_ = p.String()
			p.Pop()
			p.Pop()
			p.Pop()
			p.Pop()
		}
	})

	b.Run("PushPopOnly", func(b *testing.B) {
		b.ReportAllocs()
		var p Path
		p.Grow(8)
		for b.Loop() {
			for i := range 5 {
				p.At("level", i)
			}
			for range 5 {
				p.Pop()
			}
		}
	})

	b.Run("Under", func(b *testing.B) {
		b.ReportAllocs()
		var p Path
		p.Child("properties", "address")
		p.At("items", 0)
		p.Field("not")
		for b.Loop() {
			_ = p.Under("components.schemas.Pet")
		}
	})
}
