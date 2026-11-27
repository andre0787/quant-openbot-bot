// l2quote reconstructs a public OKX L2 day and samples the causal best prices.
package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
)

func main() {
	file := flag.String("archive", "", "full OKX .tar.gz file")
	symbol := flag.String("symbol", "", "instrument ID")
	day := flag.String("day", "", "UTC file day, YYYY-MM-DD")
	step := flag.Duration("step", 30*time.Second, "quote observation interval")
	age := flag.Duration("max-age", 30*time.Second, "maximum age of the last book event")
	flag.Parse()
	if err := run(*file, *symbol, *day, *step, *age); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path, symbol, day string, step, age time.Duration) error {
	start, err := time.Parse(time.DateOnly, day)
	if err != nil || symbol == "" || step < time.Millisecond || (24*time.Hour)%step != 0 || age < step {
		return fmt.Errorf("invalid day, instrument, sampling step or quote age")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	reader := io.TeeReader(f, h)
	z, err := gzip.NewReader(reader)
	if err != nil {
		return errors.Join(err, f.Close())
	}
	tarReader := tar.NewReader(z)
	meta, err := tarReader.Next()
	if err != nil {
		return errors.Join(err, z.Close(), f.Close())
	}
	if meta.Typeflag != tar.TypeReg || meta.Name != symbol+"-L2orderbook-400lv-"+day+".data" {
		return errors.Join(fmt.Errorf("unexpected member %q", meta.Name), z.Close(), f.Close())
	}
	clock := time.Now()
	out, err := extract(bufio.NewReaderSize(tarReader, 1<<20), symbol, start.UnixMilli(), step.Milliseconds(), age.Milliseconds())
	if err == nil {
		_, err = tarReader.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, z) // Read the gzip footer and verify its checksum.
		} else if err == nil {
			err = fmt.Errorf("archive contains more than one member")
		}
	}
	info, statErr := f.Stat()
	if err := errors.Join(err, statErr, z.Close(), f.Close()); err != nil {
		return err
	}
	out.ArchiveSHA256 = fmt.Sprintf("%x", h.Sum(nil))
	out.CompressedBytes = info.Size()
	out.UncompressedBytes = meta.Size
	out.ParseMilliseconds = time.Since(clock).Milliseconds()
	return json.NewEncoder(os.Stdout).Encode(out)
}
