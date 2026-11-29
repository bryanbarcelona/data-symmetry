package engine

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"io"
	"math/bits"
	"os"
	"sync"

	xdraw "golang.org/x/image/draw"

	// Registered decoders for pixel and perceptual hashing.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "github.com/gen2brain/heic"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	partialSegmentSize = 1 << 20                // 1 MB per segment
	partialThreshold   = 3 * partialSegmentSize // smaller files are hashed in full
	perceptualSize     = 8                      // dHash grid: 8x8 = 64 bits
)

// parallel runs fn over files with n workers and a progress bar.
func parallel(files []*File, n int, opt Options, desc string, fn func(*File)) {
	if len(files) == 0 {
		return
	}
	bar := newProgress(opt.Progress, int64(len(files)), desc)
	jobs := make(chan *File)
	var wg sync.WaitGroup
	for range min(n, len(files)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				fn(f)
				bar.add(1)
			}
		}()
	}
	for _, f := range files {
		jobs <- f
	}
	close(jobs)
	wg.Wait()
	bar.done()
}

// --- content hashes -------------------------------------------------------

func hashFull(path string) ([32]byte, error) {
	var sum [32]byte
	f, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

// hashPartial hashes the first, middle and last 1 MB of a file. It reports
// full=true when it fell back to hashing the whole file (small or changed
// files), in which case the sum is also the file's full hash.
func hashPartial(path string, size int64) (sum [32]byte, full bool, err error) {
	if size < partialThreshold {
		sum, err = hashFull(path)
		return sum, true, err
	}
	f, err := os.Open(path)
	if err != nil {
		return sum, false, err
	}
	defer f.Close()

	h := sha256.New()
	buf := make([]byte, partialSegmentSize)
	for _, off := range []int64{0, size/2 - partialSegmentSize/2, size - partialSegmentSize} {
		if _, err := f.ReadAt(buf, off); err != nil {
			// The file shrank or is unreadable mid-way: fall back to a full hash.
			sum, err = hashFull(path)
			return sum, true, err
		}
		h.Write(buf)
	}
	copy(sum[:], h.Sum(nil))
	return sum, false, nil
}

func ensureFull(files []*File, opt Options) {
	var todo []*File
	for _, f := range files {
		if !f.hasFull && !f.contentFailed {
			todo = append(todo, f)
		}
	}
	parallel(todo, opt.workers(), opt, "Hashing files", func(f *File) {
		sum, err := hashFull(f.Abs)
		if err != nil {
			f.contentFailed = true
			opt.Problems.Add(f.Abs, "hash", err)
			return
		}
		f.full, f.hasFull = sum, true
	})
}

func ensurePartial(files []*File, opt Options) {
	var todo []*File
	for _, f := range files {
		if !f.hasPartial && !f.hasFull && !f.contentFailed {
			todo = append(todo, f)
		}
	}
	parallel(todo, opt.workers(), opt, "Hashing files (partial)", func(f *File) {
		sum, full, err := hashPartial(f.Abs, f.Size)
		if err != nil {
			f.contentFailed = true
			opt.Problems.Add(f.Abs, "hash", err)
			return
		}
		if full {
			f.full, f.hasFull = sum, true
		} else {
			f.partial, f.hasPartial = sum, true
		}
	})
}

// --- image hashes ---------------------------------------------------------

// probeImages reads only image headers. Files that do not parse as a
// supported image are simply not images; that is not a problem.
func probeImages(files []*File, opt Options) {
	var todo []*File
	for _, f := range files {
		if !f.probed {
			todo = append(todo, f)
		}
	}
	parallel(todo, opt.workers(), opt, "Reading image headers", func(f *File) {
		f.probed = true
		fh, err := os.Open(f.Abs)
		if err != nil {
			opt.Problems.Add(f.Abs, "open", err)
			return
		}
		defer fh.Close()
		if cfg, _, err := image.DecodeConfig(fh); err == nil {
			f.isImage, f.width, f.height = true, cfg.Width, cfg.Height
		}
	})
}

func decodeImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

// pixelHash hashes the decoded pixels normalised to NRGBA, so the same
// picture matches across container format, encoder and metadata.
func pixelHash(path string) ([32]byte, error) {
	var sum [32]byte
	img, err := decodeImage(path)
	if err != nil {
		return sum, err
	}
	b := img.Bounds()
	canonical := image.NewNRGBA(b)
	draw.Draw(canonical, b, img, b.Min, draw.Src)
	h := sha256.New()
	fmt.Fprintf(h, "%dx%d", b.Dx(), b.Dy())
	h.Write(canonical.Pix)
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

// perceptualHash is a difference hash (dHash): a 9x8 grayscale thumbnail
// reduced to "brighter than right neighbour" bits. Relative comparisons keep
// it stable across resizing, recompression and small colour shifts.
func perceptualHash(path string) (uint64, error) {
	img, err := decodeImage(path)
	if err != nil {
		return 0, err
	}
	const w, h = perceptualSize + 1, perceptualSize
	thumb := image.NewGray(image.Rect(0, 0, w, h))
	xdraw.BiLinear.Scale(thumb, thumb.Bounds(), img, img.Bounds(), draw.Src, nil)
	var sum uint64
	for y := range h {
		for x := range perceptualSize {
			sum <<= 1
			if thumb.GrayAt(x, y).Y > thumb.GrayAt(x+1, y).Y {
				sum |= 1
			}
		}
	}
	return sum, nil
}

func hamming(a, b uint64) int { return bits.OnesCount64(a ^ b) }

func ensurePixel(files []*File, opt Options) {
	var todo []*File
	for _, f := range files {
		if f.isImage && !f.hasPixel && !f.pixelFailed {
			todo = append(todo, f)
		}
	}
	parallel(todo, opt.imageWorkers(), opt, "Hashing pixels", func(f *File) {
		sum, err := pixelHash(f.Abs)
		if err != nil {
			f.pixelFailed = true
			opt.Problems.Add(f.Abs, "decode", err)
			return
		}
		f.pixel, f.hasPixel = sum, true
	})
}

func ensurePerceptual(files []*File, opt Options) {
	var todo []*File
	for _, f := range files {
		if f.isImage && !f.hasPerceptual && !f.perceptualFailed {
			todo = append(todo, f)
		}
	}
	parallel(todo, opt.imageWorkers(), opt, "Hashing images (perceptual)", func(f *File) {
		sum, err := perceptualHash(f.Abs)
		if err != nil {
			f.perceptualFailed = true
			opt.Problems.Add(f.Abs, "decode", err)
			return
		}
		f.perceptual, f.hasPerceptual = sum, true
	})
}

// HashFull returns a file's full content hash; used to verify a copy.
func HashFull(path string) ([32]byte, error) { return hashFull(path) }
