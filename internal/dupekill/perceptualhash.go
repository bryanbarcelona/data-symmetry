package dupekill

import (
	"fmt"
	"image"
	"image/draw"
	"io"
	"math/bits"
	"os"
	"sort"
	"sync"

	xdraw "golang.org/x/image/draw"

	"github.com/schollz/progressbar/v3"
)

// perceptualHashSize is the grayscale thumbnail height used for difference
// hashing. The thumbnail is (perceptualHashSize+1) wide by perceptualHashSize
// tall, and each row's horizontal neighbor comparisons yield one bit, for a
// perceptualHashSize^2-bit hash (64 bits at size 8).
const perceptualHashSize = 8

// computePerceptualHash implements a difference hash (dHash): the image is
// downscaled to a tiny grayscale thumbnail, then reduced to a bitstring of
// "is this pixel brighter than its right neighbor" comparisons. Because the
// comparisons are relative rather than absolute, the resulting hash is
// stable across resizing, re-compression, and minor color/quality shifts —
// exactly the transformations a resize-on-upload host applies — while
// visually distinct images differ in many bits.
func computePerceptualHash(path string) (uint64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return 0, err
	}

	const w, h = perceptualHashSize + 1, perceptualHashSize
	thumb := image.NewGray(image.Rect(0, 0, w, h))
	xdraw.BiLinear.Scale(thumb, thumb.Bounds(), img, img.Bounds(), draw.Src, nil)

	var hash uint64
	for y := 0; y < h; y++ {
		for x := 0; x < perceptualHashSize; x++ {
			left := thumb.GrayAt(x, y).Y
			right := thumb.GrayAt(x+1, y).Y
			hash <<= 1
			if left > right {
				hash |= 1
			}
		}
	}
	return hash, nil
}

func hammingDistance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

// filterImages returns the subset of files that probeDimensions confirmed
// are decodable images.
func filterImages(files []*file) []*file {
	var images []*file
	for _, f := range files {
		if f.isImage {
			images = append(images, f)
		}
	}
	return images
}

// hashImagesPerceptual computes perceptual hashes for files concurrently,
// mirroring the worker-pool shape of hashImages.
func hashImagesPerceptual(files []*file, out io.Writer) {
	type job struct {
		index int
		file  *file
	}

	if len(files) == 0 {
		return
	}

	bar := progressbar.NewOptions64(int64(len(files)),
		progressbar.OptionSetDescription("Computing perceptual hashes"),
		progressbar.OptionSetWriter(out),
		progressbar.OptionShowCount(),
		progressbar.OptionSetTheme(progressbar.Theme{
			Saucer:        "█",
			SaucerHead:    "█",
			SaucerPadding: "░",
			BarStart:      "|",
			BarEnd:        "|",
		}),
	)
	defer bar.Finish()

	jobs := make(chan job, len(files))
	results := make(chan struct {
		index int
		hash  uint64
	}, len(files))

	var wg sync.WaitGroup
	numWorkers := 32
	if len(files) < numWorkers {
		numWorkers = len(files)
	}

	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if hash, err := computePerceptualHash(job.file.abs); err == nil {
					results <- struct {
						index int
						hash  uint64
					}{job.index, hash}
				}
				bar.Add(1)
			}
		}()
	}

	go func() {
		for i, f := range files {
			jobs <- job{index: i, file: f}
		}
		close(jobs)
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	for result := range results {
		files[result.index].perceptualHash = result.hash
		files[result.index].hasPerceptualHash = true
	}
}

// findPerceptualDuplicates matches cleanup images to their closest reference
// image by perceptual hash, keeping matches within threshold. This is a
// distinct code path from the exact-match modes: perceptual hashing exists
// specifically to catch images that do NOT share dimensions, file size, or
// content hash (e.g. a photo resized and re-compressed by a third-party
// host), so there is no dimension or size pre-filter — every reference
// image is compared against every cleanup image.
func findPerceptualDuplicates(referenceFiles, cleanupFiles []*file, threshold int, out *os.File) []duplicate {
	fmt.Fprintf(out, "Finding duplicates using perceptual-hash mode (threshold: %d)...\n", threshold)

	fmt.Fprintln(out, "Identifying image files...")
	probeDimensions(referenceFiles, os.Stdout)
	probeDimensions(cleanupFiles, os.Stdout)

	refImages := filterImages(referenceFiles)
	cleanupImages := filterImages(cleanupFiles)
	fmt.Fprintf(out, "%d/%d reference files are images, %d/%d cleanup files are images\n",
		len(refImages), len(referenceFiles), len(cleanupImages), len(cleanupFiles))

	fmt.Fprintln(out, "Computing perceptual hashes...")
	hashImagesPerceptual(refImages, os.Stdout)
	hashImagesPerceptual(cleanupImages, os.Stdout)

	result := matchPerceptualHashes(refImages, cleanupImages, threshold, os.Stdout)
	fmt.Fprintf(out, "Found %d duplicate groups\n", len(result))
	return result
}

// findInternalPerceptualDuplicates clusters images within a single tree by
// perceptual similarity. Files are visited in alphabetical order; each file
// either joins the first existing cluster it falls within threshold of, or
// becomes the representative of a new cluster — mirroring the "alphabetically
// first path is kept" convention used by the exact-match internal dedupe.
func findInternalPerceptualDuplicates(files []*file, threshold int, out *os.File) []duplicate {
	fmt.Fprintf(out, "Finding internal duplicates using perceptual-hash mode (threshold: %d)...\n", threshold)

	fmt.Fprintln(out, "Identifying image files...")
	probeDimensions(files, os.Stdout)
	images := filterImages(files)
	fmt.Fprintf(out, "%d/%d files are images\n", len(images), len(files))

	fmt.Fprintln(out, "Computing perceptual hashes...")
	hashImagesPerceptual(images, os.Stdout)

	result := clusterPerceptualHashes(images, threshold)
	fmt.Fprintf(out, "Found %d duplicate groups\n", len(result))
	return result
}

// matchPerceptualHashes pairs each cleanup image with its closest reference
// image by Hamming distance, keeping the pair if the distance is within
// threshold. Comparisons run concurrently across cleanup images; each worker
// scans the full reference set, since perceptual hashes cannot be indexed by
// exact key.
func matchPerceptualHashes(refs, cleanups []*file, threshold int, out io.Writer) []duplicate {
	type job struct {
		index int
		file  *file
	}
	type match struct {
		cleanupIndex int
		refIndex     int
	}

	if len(refs) == 0 || len(cleanups) == 0 {
		return nil
	}

	bar := progressbar.NewOptions64(int64(len(cleanups)),
		progressbar.OptionSetDescription("Matching perceptual hashes"),
		progressbar.OptionSetWriter(out),
		progressbar.OptionShowCount(),
		progressbar.OptionSetTheme(progressbar.Theme{
			Saucer:        "█",
			SaucerHead:    "█",
			SaucerPadding: "░",
			BarStart:      "|",
			BarEnd:        "|",
		}),
	)
	defer bar.Finish()

	jobs := make(chan job, len(cleanups))
	results := make(chan match, len(cleanups))

	var wg sync.WaitGroup
	numWorkers := 32
	if len(cleanups) < numWorkers {
		numWorkers = len(cleanups)
	}

	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if j.file.hasPerceptualHash {
					if refIndex, ok := closestReference(j.file, refs, threshold); ok {
						results <- match{cleanupIndex: j.index, refIndex: refIndex}
					}
				}
				bar.Add(1)
			}
		}()
	}

	go func() {
		for i, f := range cleanups {
			jobs <- job{index: i, file: f}
		}
		close(jobs)
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	groups := make(map[int]*duplicate)
	for m := range results {
		if dup, ok := groups[m.refIndex]; ok {
			dup.cleanup = append(dup.cleanup, cleanups[m.cleanupIndex])
		} else {
			groups[m.refIndex] = &duplicate{
				reference: refs[m.refIndex],
				cleanup:   []*file{cleanups[m.cleanupIndex]},
			}
		}
	}

	var result []duplicate
	for _, dup := range groups {
		sort.Slice(dup.cleanup, func(i, j int) bool { return dup.cleanup[i].abs < dup.cleanup[j].abs })
		result = append(result, *dup)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].reference.abs < result[j].reference.abs })

	return result
}

// closestReference finds the reference image with the smallest Hamming
// distance to target, breaking ties by path so results are deterministic.
// Reports ok=false if no reference falls within threshold.
func closestReference(target *file, refs []*file, threshold int) (index int, ok bool) {
	bestDistance := -1
	bestIndex := -1
	for i, ref := range refs {
		if !ref.hasPerceptualHash {
			continue
		}
		distance := hammingDistance(target.perceptualHash, ref.perceptualHash)
		if bestIndex == -1 || distance < bestDistance ||
			(distance == bestDistance && ref.abs < refs[bestIndex].abs) {
			bestDistance = distance
			bestIndex = i
		}
	}
	if bestIndex == -1 || bestDistance > threshold {
		return 0, false
	}
	return bestIndex, true
}

// clusterPerceptualHashes greedily groups images by mutual similarity to a
// cluster's representative (the alphabetically first image assigned to it).
func clusterPerceptualHashes(images []*file, threshold int) []duplicate {
	sorted := make([]*file, 0, len(images))
	for _, f := range images {
		if f.hasPerceptualHash {
			sorted = append(sorted, f)
		}
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].abs < sorted[j].abs })

	var groups []*duplicate
	for _, f := range sorted {
		placed := false
		for _, dup := range groups {
			if hammingDistance(f.perceptualHash, dup.reference.perceptualHash) <= threshold {
				dup.cleanup = append(dup.cleanup, f)
				placed = true
				break
			}
		}
		if !placed {
			groups = append(groups, &duplicate{reference: f})
		}
	}

	var result []duplicate
	for _, dup := range groups {
		if len(dup.cleanup) == 0 {
			continue
		}
		result = append(result, *dup)
	}
	return result
}
