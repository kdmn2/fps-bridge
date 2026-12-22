package gui

import (
	"image"
	"os"

	"golang.org/x/image/webp"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// pictureOp is a decoded picture; op is nil while it loads or when it cannot be shown.
type pictureOp struct{ op *paint.ImageOp }

// picture draws a package's picture at the left of its row, nothing without one.
func (u *ui) picture(gtx layout.Context, file string) layout.Dimensions {
	if file == "" {
		return layout.Dimensions{}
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
	return layout.Inset{Right: u.dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(gtx.Dp(u.dp(88)), gtx.Dp(u.dp(50)))
		gtx.Constraints = layout.Exact(size)
		defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(u.dp(5))).Push(gtx.Ops).Pop()
		paint.Fill(gtx.Ops, u.theme.panel)
		if p.op != nil {
			widget.Image{Src: *p.op, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
		}
		return layout.Dimensions{Size: size}
	})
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
