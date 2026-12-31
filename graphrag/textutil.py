"""Shared text helpers. No third-party imports."""

import hashlib
import re

STOPWORDS = frozenset(
    """
    a an the and or but if then else of to in on at by for with from as is are was were be been
    being this that these those it its into over under about after before between during without
    within which who whom whose what when where why how does do did has have had not no yes can
    could should would will may might must than too very also just more most some any each every
    all both few many such other only own same so up down out off again further once here there
    i you he she we they them his her their our your my me him us
    """.split()
)

WORD_RE = re.compile(r"[A-Za-z0-9][A-Za-z0-9_'-]*")
SENTENCE_SPLIT_RE = re.compile(r"(?<=[.!?])\s+(?=[A-Z0-9\"'(])")
TOKEN_COUNT_RE = re.compile(r"\w+|[^\w\s]")


def tokenize(text):
    return [w.lower() for w in WORD_RE.findall(text)]


def content_words(text):
    out = []
    for w in tokenize(text):
        if w in STOPWORDS:
            continue
        if len(w) < 2 and not w.isdigit():
            continue
        out.append(w)
    return out


def split_paragraphs(text):
    parts = re.split(r"\n\s*\n", text.strip())
    return [re.sub(r"[ \t]+", " ", p).strip() for p in parts if p.strip()]


def split_sentences(text):
    text = re.sub(r"\s+", " ", text).strip()
    if not text:
        return []
    return [p.strip() for p in SENTENCE_SPLIT_RE.split(text) if p.strip()]


def estimate_tokens(text):
    if not text:
        return 0
    return len(TOKEN_COUNT_RE.findall(text))


def sha256_text(text):
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def normalize_name(name):
    name = name.strip().lower().replace("\u2019", "'")
    name = re.sub(r"'s\b", "", name)
    name = re.sub(r"[^a-z0-9]+", " ", name).strip()
    return name


def slugify(name):
    base = normalize_name(name)
    slug = re.sub(r"[^a-z0-9]+", "_", base).strip("_")
    return slug or "node"


def stem_key(word):
    w = word.lower()
    for suffix in ("ing", "ed", "es", "s"):
        if len(w) > len(suffix) + 3 and w.endswith(suffix):
            return w[: -len(suffix)]
    return w


def term_matches(term, word):
    if term == word:
        return True
    if len(term) >= 3 and len(word) >= 3:
        if word.startswith(term) or term.startswith(word):
            return True
    if len(term) >= 5 and len(word) >= 5 and term[:5] == word[:5]:
        return True
    return stem_key(term) == stem_key(word)
