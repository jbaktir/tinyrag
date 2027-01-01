package embed

import (
	"math"
	"sync"
)

// Embed returns the L2-normalized CLS embedding of text (no query prefix).
func (m *Model) Embed(text string) []float32 {
	return m.embedIDs(m.tokenize(text, m.h.maxPos))
}

// EmbedQuery embeds a question with the BGE v1.5 query instruction.
func (m *Model) EmbedQuery(question string) []float32 {
	return m.Embed(QueryPrefix + question)
}

func (m *Model) embVec(ids []int32) []float32 {
	h := m.h
	L := len(ids)
	x := make([]float32, L*h.dim)
	lnW := m.floats[m.embLNWeight : m.embLNWeight+h.dim]
	lnB := m.floats[m.embLNBias : m.embLNBias+h.dim]
	for t, id := range ids {
		base := t * h.dim
		wordRow := m.wordOff + int(id)*h.dim
		posRow := m.posOff + t*h.dim
		typeRow := m.typeOff
		ws := m.floats[m.wordScale+int(id)]
		ps := m.floats[m.posScale+t]
		ts := m.floats[m.typeScale]
		for d := 0; d < h.dim; d++ {
			v := float32(m.weights[wordRow+d])*ws + float32(m.weights[posRow+d])*ps + float32(m.weights[typeRow+d])*ts
			x[base+d] = v
		}
		// LayerNorm over the token vector.
		mean := float32(0)
		for d := 0; d < h.dim; d++ {
			mean += x[base+d]
		}
		mean /= float32(h.dim)
		varsum := float32(0)
		for d := 0; d < h.dim; d++ {
			diff := x[base+d] - mean
			varsum += diff * diff
		}
		inv := float32(1.0 / math.Sqrt(float64(varsum/float32(h.dim)+layerNormEps)))
		for d := 0; d < h.dim; d++ {
			x[base+d] = (x[base+d]-mean)*inv*lnW[d] + lnB[d]
		}
	}
	headDim := h.dim / h.heads
	scaleAttn := float32(1.0 / math.Sqrt(float64(headDim)))
	q := make([]float32, L*h.dim)
	k := make([]float32, L*h.dim)
	v := make([]float32, L*h.dim)
	ctx := make([]float32, L*h.dim)
	tmp := make([]float32, h.dim)
	inter := make([]float32, h.intermediate)
	resid := make([]float32, L*h.dim)
	for layer := 0; layer < h.layers; layer++ {
		lw := m.layerWeightBase + layer*m.layerWeightStride
		lf := m.layerFloatBase + layer*m.layerFloatStride
		ls := m.layerScaleBase + layer*m.layerScaleStride
		qBias := lf
		kBias := qBias + h.dim
		vBias := kBias + h.dim
		oBias := vBias + h.dim
		attnLNw := oBias + h.dim
		attnLNb := attnLNw + h.dim
		interBias := attnLNb + h.dim
		outBias := interBias + h.intermediate
		outLNw := outBias + h.dim
		outLNb := outLNw + h.dim
		qW := lw
		kW := qW + h.dim*h.dim
		vW := kW + h.dim*h.dim
		oW := vW + h.dim*h.dim
		interW := oW + h.dim*h.dim
		outW := interW + h.intermediate*h.dim
		qS := ls
		kS := qS + h.dim
		vS := kS + h.dim
		oS := vS + h.dim
		interS := oS + h.dim
		outS := interS + h.intermediate

		// Project Q, K, V for all tokens.
		for t := 0; t < L; t++ {
			xb := t * h.dim
			m.matvec(x[xb:xb+h.dim], m.weights[qW:qW+h.dim*h.dim], m.floats[qS:qS+h.dim], m.floats[qBias:qBias+h.dim], q[t*h.dim:(t+1)*h.dim])
			m.matvec(x[xb:xb+h.dim], m.weights[kW:kW+h.dim*h.dim], m.floats[kS:kS+h.dim], m.floats[kBias:kBias+h.dim], k[t*h.dim:(t+1)*h.dim])
			m.matvec(x[xb:xb+h.dim], m.weights[vW:vW+h.dim*h.dim], m.floats[vS:vS+h.dim], m.floats[vBias:vBias+h.dim], v[t*h.dim:(t+1)*h.dim])
		}
		// Attention per head.
		for head := 0; head < h.heads; head++ {
			hb := head * headDim
			for t := 0; t < L; t++ {
				qb := t*h.dim + hb
				scores := make([]float32, L)
				maxScore := float32(-1e30)
				for s := 0; s < L; s++ {
					kb := s*h.dim + hb
					dot := float32(0)
					for d := 0; d < headDim; d++ {
						dot += q[qb+d] * k[kb+d]
					}
					sc := dot * scaleAttn
					scores[s] = sc
					if sc > maxScore {
						maxScore = sc
					}
				}
				sum := float32(0)
				for s := 0; s < L; s++ {
					e := float32(math.Exp(float64(scores[s] - maxScore)))
					scores[s] = e
					sum += e
				}
				cb := t*h.dim + hb
				for d := 0; d < headDim; d++ {
					ctx[cb+d] = 0
				}
				for s := 0; s < L; s++ {
					w := scores[s] / sum
					vb := s*h.dim + hb
					for d := 0; d < headDim; d++ {
						ctx[cb+d] += w * v[vb+d]
					}
				}
			}
		}
		// Attention output projection + residual + layer norm.
		for t := 0; t < L; t++ {
			m.matvec(ctx[t*h.dim:(t+1)*h.dim], m.weights[oW:oW+h.dim*h.dim], m.floats[oS:oS+h.dim], m.floats[oBias:oBias+h.dim], tmp)
			xb := t * h.dim
			for d := 0; d < h.dim; d++ {
				resid[xb+d] = x[xb+d] + tmp[d]
			}
		}
		layerNormRows(resid, x, L, h.dim, m.floats[attnLNw:attnLNw+h.dim], m.floats[attnLNb:attnLNb+h.dim])
		// FFN.
		for t := 0; t < L; t++ {
			xb := t * h.dim
			m.matvec(x[xb:xb+h.dim], m.weights[interW:interW+h.intermediate*h.dim], m.floats[interS:interS+h.intermediate], m.floats[interBias:interBias+h.intermediate], inter)
			for i := 0; i < h.intermediate; i++ {
				val := inter[i]
				inter[i] = 0.5 * val * (1.0 + float32(math.Erf(float64(val)*0.7071067811865476)))
			}
			m.matvec(inter, m.weights[outW:outW+h.dim*h.intermediate], m.floats[outS:outS+h.dim], m.floats[outBias:outBias+h.dim], tmp)
			for d := 0; d < h.dim; d++ {
				resid[xb+d] = x[xb+d] + tmp[d]
			}
		}
		layerNormRows(resid, x, L, h.dim, m.floats[outLNw:outLNw+h.dim], m.floats[outLNb:outLNb+h.dim])
	}
	return x[:h.dim]
}

func layerNormRows(src, dst []float32, rows, dim int, gamma, beta []float32) {
	for t := 0; t < rows; t++ {
		base := t * dim
		row := src[base : base+dim]
		mean := float32(0)
		for d := 0; d < dim; d++ {
			mean += row[d]
		}
		mean /= float32(dim)
		varsum := float32(0)
		for d := 0; d < dim; d++ {
			diff := row[d] - mean
			varsum += diff * diff
		}
		inv := float32(1.0 / math.Sqrt(float64(varsum/float32(dim)+layerNormEps)))
		out := dst[base : base+dim]
		for d := 0; d < dim; d++ {
			out[d] = (row[d]-mean)*inv*gamma[d] + beta[d]
		}
	}
}

func (m *Model) matvec(x []float32, weights []int8, scales []float32, bias []float32, out []float32) {
	dim := len(x)
	for j := range out {
		row := weights[j*dim : (j+1)*dim]
		var s0, s1, s2, s3 float32
		i := 0
		for ; i+4 <= dim; i += 4 {
			s0 += float32(row[i]) * x[i]
			s1 += float32(row[i+1]) * x[i+1]
			s2 += float32(row[i+2]) * x[i+2]
			s3 += float32(row[i+3]) * x[i+3]
		}
		acc := s0 + s1 + s2 + s3
		for ; i < dim; i++ {
			acc += float32(row[i]) * x[i]
		}
		out[j] = acc*scales[j] + bias[j]
	}
}

func (m *Model) embedIDs(ids []int32) []float32 {
	cls := m.embVec(ids)[:m.h.dim]
	norm := float32(0)
	for _, v := range cls {
		norm += v * v
	}
	if norm > 0 {
		inv := float32(1.0 / math.Sqrt(float64(norm)))
		for i := range cls {
			cls[i] *= inv
		}
	}
	return cls
}

// EmbedBatch embeds texts in parallel across workers. Results keep input order.
func (m *Model) EmbedBatch(texts []string, workers int) [][]float32 {
	out := make([][]float32, len(texts))
	if workers < 1 {
		workers = 1
	}
	if workers > len(texts) {
		workers = len(texts)
	}
	if workers <= 1 {
		for i, text := range texts {
			out[i] = m.Embed(text)
		}
		return out
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				out[i] = m.Embed(texts[i])
			}
		}()
	}
	for i := range texts {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return out
}

// EmbedQueries embeds questions with the query prefix.
func (m *Model) EmbedQueries(questions []string, workers int) [][]float32 {
	texts := make([]string, len(questions))
	for i, q := range questions {
		texts[i] = QueryPrefix + q
	}
	return m.EmbedBatch(texts, workers)
}
