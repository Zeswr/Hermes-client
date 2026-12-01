package mobile

import (
	"errors"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

// DecodeQR reads a QR code from a grayscale picture (one byte per pixel,
// width*height, e.g. the camera's Y plane); "" when there is none.
func DecodeQR(gray []byte, width, height int32) (string, error) {
	if int(width)*int(height) > len(gray) || width <= 0 || height <= 0 {
		return "", errors.New("bad picture size")
	}
	src, err := gozxing.NewPlanarYUVLuminanceSource(gray, int(width), int(height), 0, 0, int(width), int(height), false)
	if err != nil {
		return "", err
	}
	bmp, err := gozxing.NewBinaryBitmap(gozxing.NewHybridBinarizer(src))
	if err != nil {
		return "", err
	}
	hints := map[gozxing.DecodeHintType]interface{}{gozxing.DecodeHintType_TRY_HARDER: true}
	res, err := qrcode.NewQRCodeReader().Decode(bmp, hints)
	if err != nil {
		return "", nil // no code in this frame
	}
	return res.GetText(), nil
}
