package gui

import (
	"image"
	"os"

	"golang.org/x/image/webp"

	"gioui.org/layout"
	"gioui.org/op/paint"
)

// pictureOp is a decoded picture; op is nil while it loads or when it cannot be shown.
type pictureOp struct{ op *paint.ImageOp }

// picture draws a package's picture at the left of its row, nothing without one.
func (u *ui) picture(gtx layout.Context, file string) layout.Dimensions {
	return u.pictureSize(gtx, file, 88, 50, 12)
}

// pictureOf is a picture, decoded in the background when it is first asked for; nil for none.
func (u *ui) pictureOf(file string) *pictureOp {
	if file == "" {
		return nil
	}
	if u.pictures == nil {
		u.pictures = map[string]*pictureOp{}
	}
	p := u.pictures[file]
	if p == nil {
		p = &pictureOp{}
		u.pictures[file] = p
		go func() {
			img := decodePicture(file)
			if img == nil {
				return
			}
			op := paint.NewImageOp(img)
			pending <- func() { p.op = &op }
			u.w.Invalidate()
		}()
	}
	return p
}

func decodePicture(file string) image.Image {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	cfg, err := webp.DecodeConfig(f)
	if err != nil || cfg.Width > 2048 || cfg.Height > 2048 {
		return nil
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil
	}
	img, err := webp.Decode(f)
	if err != nil {
		return nil
	}
	return img
}
