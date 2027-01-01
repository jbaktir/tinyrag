#!/usr/bin/env python3
"""Build a compact TINYEMB1 model file for tinyrag from a BAAI/bge-small-en-v1.5 folder.

Usage: python3 scripts/build_embed_model.py HF_MODEL_DIR OUT.tiny

HF_MODEL_DIR needs config.json, vocab.txt and model.safetensors. Needs numpy and
safetensors (offline model build only; the Go runtime uses no third-party code).
Weights are quantized per row to int8 with fp32 scales. The output is about
33.9 MB for bge-small-en-v1.5.
"""
import json, struct, sys, os
import numpy as np
from safetensors.numpy import load_file

if len(sys.argv)!=3:
    sys.exit('usage: python3 scripts/build_embed_model.py HF_MODEL_DIR OUT.tiny')
src=sys.argv[1]; out=sys.argv[2]
cfg=json.load(open(os.path.join(src,'config.json')))
vocab_lines=[l.rstrip('\n') for l in open(os.path.join(src,'vocab.txt'),encoding='utf-8')]
vocab={str(i):t for i,t in enumerate(vocab_lines)}
vocab_size=cfg['vocab_size']; dim=cfg['hidden_size']; layers=cfg['num_hidden_layers']; heads=cfg['num_attention_heads']; inter=cfg['intermediate_size']; maxpos=cfg['max_position_embeddings']
assert vocab_size==len(vocab)
w=load_file(os.path.join(src,'model.safetensors'))
def q(mat):
    mat=mat.astype(np.float32)
    mx=np.max(np.abs(mat),axis=1,keepdims=True)
    scale=np.where(mx>0, mx/127.0, 1.0).astype(np.float32)
    qv=np.clip(np.rint(mat/scale),-127,127).astype(np.int8)
    return qv, scale.reshape(-1)
floats=[]; qbytes=[]; scales=[]
def add_mat(name): # [out,in]
    qv,sc=q(w[name]); qbytes.append(qv.tobytes()); scales.append(sc)
def add_vec(name): floats.append(w[name].astype(np.float32).reshape(-1))
# build vocab lines separated by newline (tokens don't contain newline)
tokens=[vocab[str(i)] for i in range(vocab_size)]
assert all('\n' not in t for t in tokens)
vocab_bytes='\n'.join(tokens).encode('utf-8')
# float section
floats.append(w['embeddings.LayerNorm.weight'].astype(np.float32).reshape(-1))
floats.append(w['embeddings.LayerNorm.bias'].astype(np.float32).reshape(-1))
# matrices order
add_mat('embeddings.word_embeddings.weight')
add_mat('embeddings.position_embeddings.weight')
add_mat('embeddings.token_type_embeddings.weight')
for i in range(layers):
    p=f'encoder.layer.{i}.'
    for n in ['attention.self.query','attention.self.key','attention.self.value','attention.output.dense','intermediate.dense','output.dense']:
        add_mat(p+n+'.weight')
# vectors and layer norms per layer (floats order: per layer all biases/norms)
for i in range(layers):
    p=f'encoder.layer.{i}.'
    add_vec(p+'attention.self.query.bias')
    add_vec(p+'attention.self.key.bias')
    add_vec(p+'attention.self.value.bias')
    add_vec(p+'attention.output.dense.bias')
    add_vec(p+'attention.output.LayerNorm.weight')
    add_vec(p+'attention.output.LayerNorm.bias')
    add_vec(p+'intermediate.dense.bias')
    add_vec(p+'output.dense.bias')
    add_vec(p+'output.LayerNorm.weight')
    add_vec(p+'output.LayerNorm.bias')
# Scales were collected during add_mat in the same order as the int8 matrices.
scale_bytes=b''.join(s.astype(np.float32).tobytes() for s in scales)
float_bytes=b''.join(f.astype(np.float32).tobytes() for f in floats)+scale_bytes
int8_bytes=b''.join(qbytes)
header_size=128
vocab_off=header_size
float_off=vocab_off+len(vocab_bytes)
int8_off=float_off+len(float_bytes)
total=int8_off+len(int8_bytes)
buf=bytearray(header_size)
buf[0:8]=b'TINYEMB1'
def put(off,val,fmt):
    struct.pack_into(fmt,buf,off,val)
put(8,1,'<I'); put(12,dim,'<I'); put(16,layers,'<I'); put(20,heads,'<I'); put(24,inter,'<I')
put(28,vocab_size,'<I'); put(32,maxpos,'<I'); put(36,101,'<I'); put(40,102,'<I'); put(44,100,'<I'); put(48,0,'<I')
put(56,vocab_off,'<Q'); put(64,len(vocab_bytes),'<Q'); put(72,float_off,'<Q'); put(80,len(float_bytes),'<Q'); put(88,int8_off,'<Q'); put(96,len(int8_bytes),'<Q')
with open(out,'wb') as f:
    f.write(buf); f.write(vocab_bytes); f.write(float_bytes); f.write(int8_bytes)
print('wrote',out,total,'bytes vocab',len(vocab_bytes),'float',len(float_bytes),'int8',len(int8_bytes))
