package v1

import (
	"encoding/binary"
	"math"
	"strings"
)

const (
	NewsEmbedPath    = "/v1/news/embeddings"
	NewsModel        = "text-embedding-3-small"
	NewsDimensions   = 512
	NewsSpace        = "text-embedding-3-small/512/title-summary-v1"
	NewsBatch        = 8
	NewsNanoPerToken = 20 // $0.02 per million standard input tokens.
)

type NewsEmbedRequest struct {
	Space string
	Texts []string
}
type NewsEmbeddings struct {
	Space   string
	Vectors [][]byte
	Input   int64
	Status  string
}

func (q NewsEmbedRequest) Reserve() int64 {
	if q.Space != NewsSpace || len(q.Texts) == 0 || len(q.Texts) > NewsBatch {
		return 0
	}
	var n int
	for _, s := range q.Texts {
		if strings.TrimSpace(s) == "" || len(s) > 1024 {
			return 0
		}
		n += len(s) + 4
	}
	return int64(n)
}

// Pack validates and normalizes a provider vector once before encoding float32 LE.
func PackNewsVector(v []float64) []byte {
	if len(v) != NewsDimensions {
		return nil
	}
	var norm float64
	for _, x := range v {
		norm += x * x
	}
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return nil
	}
	norm = math.Sqrt(norm)
	out := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(float32(x/norm)))
	}
	return out
}

func NewsSimilarity(a, b []byte) (float64, bool) {
	if len(a) != 4*NewsDimensions || len(b) != len(a) {
		return 0, false
	}
	var dot, na, nb float64
	for i := 0; i < len(a); i += 4 {
		x := float64(math.Float32frombits(binary.LittleEndian.Uint32(a[i:])))
		y := float64(math.Float32frombits(binary.LittleEndian.Uint32(b[i:])))
		dot += x * y
		na += x * x
		nb += y * y
	}
	if !(na > 0.999 && na < 1.001 && nb > 0.999 && nb < 1.001) {
		return 0, false
	}
	return dot / math.Sqrt(na*nb), true
}
