//go:build ignore

// Run from internal/ocr with go run ./testdata/gen.go.
package main

import (
	"image"
	"image/draw"
	"image/png"
	"log"
	"os"
	"path/filepath"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

func main() {
	write("chinese.png", "msyh.ttc", []string{"晴天 - 周杰伦", "七里香 - 周杰伦", "后来 - 刘若英"})
	write("japanese.png", "YuGothM.ttc", []string{"春日影 - CRYCHIC", "夜に駆ける - YOASOBI"})
	write("mixed.png", "msyh.ttc", []string{"稻香 - 周杰伦", "Hey Jude - The Beatles", "Love Story - Taylor Swift"})
}

func write(name, fontName string, lines []string) {
	data, err := os.ReadFile(filepath.Join(os.Getenv("WINDIR"), "Fonts", fontName))
	check(err)
	collection, err := opentype.ParseCollection(data)
	check(err)
	selected, err := collection.Font(0)
	check(err)
	face, err := opentype.NewFace(selected, &opentype.FaceOptions{Size: 48, DPI: 72, Hinting: font.HintingFull})
	check(err)
	defer face.Close()

	img := image.NewRGBA(image.Rect(0, 0, 720, len(lines)*78+24))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	d := font.Drawer{Dst: img, Src: image.Black, Face: face}
	for i, line := range lines {
		d.Dot = fixed.P(36, img.Bounds().Min.Y+65+i*78)
		d.DrawString(line)
	}

	file, err := os.Create(filepath.Join("testdata", name))
	check(err)
	check(png.Encode(file, img))
	check(file.Close())
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
