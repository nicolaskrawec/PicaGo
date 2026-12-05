module github.com/nicolaskrawec/PicaGo

go 1.26.4

require (
	github.com/bep/imagemeta v1.0.0
	github.com/gen2brain/jpegn v0.6.1
	github.com/hajimehoshi/ebiten/v2 v2.9.11
	golang.org/x/image v0.45.0
	golang.org/x/sys v0.47.0
)

require (
	github.com/ebitengine/gomobile v0.0.0-20250923094054-ea854a63cce1 // indirect
	github.com/ebitengine/hideconsole v1.0.0 // indirect
	github.com/ebitengine/purego v0.9.0 // indirect
	github.com/jezek/xgb v1.1.1 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)

// Modified copy with faster 4:2:2 upsampling and EXIF rotation, see third_party/jpegn/PICAGO.md.
replace github.com/gen2brain/jpegn => ./third_party/jpegn
