package regionflags

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestNextRecognizesFlagPairsAndRunes(t *testing.T) {
	tok, rest, _, flag := Next("🇭🇰 香港")
	if !flag || tok != "🇭🇰" || rest != " 香港" {
		t.Fatalf("Next flag = (%q, %q, %v)", tok, rest, flag)
	}
	tok, rest, r, flag := Next(rest)
	if flag || tok != " " || r != ' ' || rest != "香港" {
		t.Fatalf("Next space = (%q, %q, %q, %v)", tok, rest, r, flag)
	}
	// Single lone regional indicator must not be treated as a flag pair.
	tok, rest, _, flag = Next("🇭A")
	if flag || tok != "🇭" || rest != "A" {
		t.Fatalf("Next lone indicator = (%q, %q, %v)", tok, rest, flag)
	}
}

func TestDrawScaled1xAnd2xWithRoundedCorners(t *testing.T) {
	bg := color.RGBA{255, 255, 255, 255}
	for _, tc := range []struct {
		name  string
		width int
		scale int
	}{
		{"1x compact", 16, 1},
		{"2x 28px", 28, 2},
		{"2x 32px", 32, 2},
		{"upscaled 64px", 64, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := max(1, (tc.width*3+2)/4)
			img := image.NewRGBA(image.Rect(0, 0, tc.width+8, h+8))
			draw.Draw(img, img.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)

			DrawScaled(img, 4, 4, tc.width, tc.scale, "🇯🇵")

			// Center of JP flag must be red.
			center := img.RGBAAt(4+tc.width/2, 4+h/2)
			if center.R < 150 || center.R <= center.G+50 {
				t.Fatalf("JP flag center = %v, expected red", center)
			}
			// Corner pixel (4, 4) is outside or lightly anti-aliased by rounded corners.
			corner := img.RGBAAt(4, 4)
			if tc.scale >= 2 {
				if corner != bg {
					t.Fatalf("2x rounded corner pixel = %v, expected background %v", corner, bg)
				}
			} else if corner.R < 235 || corner.G < 235 || corner.B < 235 {
				t.Fatalf("1x rounded corner pixel = %v, expected light AA blend near %v", corner, bg)
			}
			// Top inset border should darken white flag edge on light background.
			topMid := img.RGBAAt(4+tc.width/2, 4)
			if topMid == bg {
				t.Fatalf("expected subtle inset border on JP top edge, got untouched white")
			}
		})
	}
}

func TestDrawWithDarkBorderAndInvalidInputs(t *testing.T) {
	darkBg := color.RGBA{17, 24, 39, 255}
	img := image.NewRGBA(image.Rect(0, 0, 48, 40))
	draw.Draw(img, img.Bounds(), image.NewUniform(darkBg), image.Point{}, draw.Src)

	DrawWithOptions(img, 8, 8, 32, "🇩🇪", DrawOptions{
		Scale:       2,
		BorderColor: color.RGBA{255, 255, 255, 64},
	})
	// Top stripe of DE is black; with light border, top edge should be brighter than pure black.
	topEdge := img.RGBAAt(8+16, 8)
	if topEdge.R < 30 || topEdge.G < 30 || topEdge.B < 30 {
		t.Fatalf("expected light border on dark theme flag edge, got %v", topEdge)
	}

	// Invalid / empty / out-of-bounds inputs must not panic.
	Draw(nil, 0, 0, 16, "🇺🇸")
	Draw(img, 0, 0, 0, "🇺🇸")
	Draw(img, 0, 0, 16, "")
	Draw(img, 0, 0, 16, "US")
	Draw(img, -100, -100, 16, "🇺🇸")
	Draw(img, 100, 100, 16, "🇺🇸")
}
