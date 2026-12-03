package display

import "testing"

func TestRenderDrawsTextAndBar(t *testing.T) {
	img := Render(Screen{Title: "Battery ATtiny", Line: "Writing firmware", Progress: 0.5})
	lit := func(x0, x1, y0, y1 int) int {
		n := 0
		for x := x0; x < x1; x++ {
			for y := y0; y < y1; y++ {
				if img.BitAt(x, y) {
					n++
				}
			}
		}
		return n
	}
	if lit(0, width, 0, 13) == 0 || lit(0, width, 13, 26) == 0 {
		t.Fatal("text not drawn")
	}
	if lit(1, 63, 29, 31) != 62*2 {
		t.Fatal("first half of the bar not filled")
	}
	if lit(65, 127, 29, 31) != 0 {
		t.Fatal("second half of the bar filled")
	}
}

func TestNoBarWithoutProgress(t *testing.T) {
	img := Render(Screen{Title: "Ready", Progress: -1})
	for x := range width {
		if img.BitAt(x, 31) {
			t.Fatal("bar drawn")
		}
	}
}

func TestFit(t *testing.T) {
	if got := fit("short"); got != "short" {
		t.Fatal(got)
	}
	if got := fit("a line that is far too long for the screen"); len([]rune(got)) != maxChars {
		t.Fatalf("%q is %d long", got, len(got))
	}
}

func TestNilOLEDDoesNothing(t *testing.T) {
	var o *OLED
	o.Show(Screen{Title: "x"})
}
