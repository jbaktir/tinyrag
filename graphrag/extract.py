"""Entity and relation extraction.

Two extractors share one output shape:

    {"entities": [{"name", "type"}],
     "relations": [{"source", "type", "target", "evidence"}],
     "method": "offline-rules" | "llm"}

The offline extractor is deterministic rule-based: capitalised name phrases
and a small cue-verb lexicon. The LLM extractor asks the local model for JSON
and parses it defensively; a broken reply never crashes the pipeline.
"""

import json
import re

from graphrag.textutil import split_sentences

CAP_STOPWORDS = frozenset(
    """
    the a an this that these those it its in on at for to from by with as if when while after
    before each every all some most many both one two three also however but and or so then
    there here he she they we you his her their our your my no not
    """.split()
)

ORG_SUFFIXES = frozenset(["labs", "lab", "institute", "inc", "corp", "company", "university", "foundation", "group"])

CAP_RE = re.compile(r"\b([A-Z][A-Za-z0-9'-]*(?:\s+[A-Z][A-Za-z0-9'-]*)*)")

# (phrase, relation type, passive). Passive cues flip subject and object.
CUE_TABLE = [
    ("is maintained by", "MAINTAINS", True),
    ("was maintained by", "MAINTAINS", True),
    ("is used by", "USES", True),
    ("is owned by", "OWNS", True),
    ("is built by", "BUILT", True),
    ("was built by", "BUILT", True),
    ("is led by", "LEADS", True),
    ("is designed by", "DESIGNED", True),
    ("was designed by", "DESIGNED", True),
    ("is employed by", "EMPLOYS", True),
    ("is indexed by", "INDEXES", True),
    ("is replaced by", "REPLACES", True),
    ("built by", "BUILT", True),
    ("designed by", "DESIGNED", True),
    ("maintained by", "MAINTAINS", True),
    ("depends on", "DEPENDS_ON", False),
    ("relies on", "DEPENDS_ON", False),
    ("is part of", "PART_OF", False),
    ("reads from", "READS_FROM", False),
    ("delivers to", "DELIVERS_TO", False),
    ("sends to", "SENDS_TO", False),
    ("writes to", "WRITES_TO", False),
    ("runs in", "RUNS_IN", False),
    ("runs on", "RUNS_ON", False),
    ("works from", "WORKS_FROM", False),
    ("works at", "WORKS_AT", False),
    ("is a", "IS_A", False),
    ("uses", "USES", False),
    ("use", "USES", False),
    ("maintains", "MAINTAINS", False),
    ("maintain", "MAINTAINS", False),
    ("stores", "STORES", False),
    ("store", "STORES", False),
    ("keeps", "STORES", False),
    ("indexes", "INDEXES", False),
    ("hosts", "HOSTS", False),
    ("employs", "EMPLOYS", False),
    ("employ", "EMPLOYS", False),
    ("leads", "LEADS", False),
    ("lead", "LEADS", False),
    ("owns", "OWNS", False),
    ("wrote", "WROTE", False),
    ("writes", "WRITES", False),
    ("designed", "DESIGNED", False),
    ("designs", "DESIGNS", False),
    ("built", "BUILT", False),
    ("reads", "READS", False),
    ("delivers", "DELIVERS_TO", False),
    ("shows", "SHOWS", False),
    ("replaced", "REPLACED", False),
    ("reviews", "REVIEWS", False),
    ("reviewed", "REVIEWS", False),
    ("contains", "CONTAINS", False),
    ("issues", "ISSUES", False),
]

CUE_PATTERNS = []
for _phrase, _rel, _passive in sorted(CUE_TABLE, key=lambda item: -len(item[0])):
    CUE_PATTERNS.append((re.compile(r"(?<![A-Za-z])" + re.escape(_phrase) + r"(?![A-Za-z])", re.IGNORECASE), _rel, _passive, _phrase))


def _clean_candidate(raw):
    words = raw.strip().split()
    while words and words[0].lower() in CAP_STOPWORDS and words[0].islower() is False:
        words.pop(0)
    while words and words[-1].lower() in CAP_STOPWORDS:
        words.pop()
    if not words:
        return ""
    joined = " ".join(words).strip(" -'")
    if not joined:
        return ""
    if len(words) == 1 and joined.lower() in CAP_STOPWORDS:
        return ""
    return joined


def guess_type(name):
    words = [w.lower().strip(".,") for w in name.split()]
    if words and words[-1] in ORG_SUFFIXES:
        return "ORG"
    return "entity"


def extract_entities_from_text(text):
    """Return list of (name, start, end) in text order, deduplicated by span."""
    found = []
    seen = set()
    for match in CAP_RE.finditer(text):
        cleaned = _clean_candidate(match.group(1))
        if not cleaned:
            continue
        # keep the span of the cleaned phrase when it lost leading stopwords
        start = match.start(1)
        if text[start:].lower().startswith(cleaned.lower()):
            end = start + len(cleaned)
        else:
            pos = text.lower().find(cleaned.lower(), match.start(1), match.end(1) + 1)
            if pos < 0:
                continue
            start = pos
            end = pos + len(cleaned)
        key = (cleaned.lower(), start, end)
        if key in seen:
            continue
        seen.add(key)
        found.append((cleaned, start, end))
    found.sort(key=lambda item: (item[1], item[2]))
    return found


def _split_clauses(sentence):
    parts = re.split(r";\s+|,\s+and\s+", sentence)
    return [p.strip() for p in parts if p.strip()]


def _find_cues(clause):
    cues = []
    for pattern, rel, passive, phrase in CUE_PATTERNS:
        for match in pattern.finditer(clause):
            cues.append((match.start(), match.end(), rel, passive, phrase))
    cues.sort(key=lambda item: (item[0], -(item[1] - item[0])))
    return cues


def extract_from_sentence(sentence):
    entities = []
    relations = []
    for clause in _split_clauses(sentence):
        ents = extract_entities_from_text(clause)
        if not ents:
            continue
        for name, start, end in ents:
            entities.append({"name": name, "type": guess_type(name)})
        cues = _find_cues(clause)
        if len(ents) < 2 or not cues:
            continue
        for i in range(len(ents)):
            for j in range(len(ents)):
                if i == j:
                    continue
                subj = ents[i]
                obj = ents[j]
                if subj[1] >= obj[1]:
                    continue
                best = None
                for cue_start, cue_end, rel, passive, phrase in cues:
                    if cue_start >= subj[2] and cue_end <= obj[1]:
                        best = (cue_start, cue_end, rel, passive, phrase)
                if best is None:
                    continue
                _, _, rel, passive, _ = best
                if passive:
                    source, target = obj[0], subj[0]
                else:
                    source, target = subj[0], obj[0]
                if source.lower() == target.lower():
                    continue
                relations.append(
                    {
                        "source": source,
                        "type": rel,
                        "target": target,
                        "evidence": clause,
                    }
                )
    # dedupe, keep order
    seen_entities = set()
    unique_entities = []
    for item in entities:
        key = item["name"].lower()
        if key in seen_entities:
            continue
        seen_entities.add(key)
        unique_entities.append(item)
    seen_relations = set()
    unique_relations = []
    for item in relations:
        key = (item["source"].lower(), item["type"], item["target"].lower())
        if key in seen_relations:
            continue
        seen_relations.add(key)
        unique_relations.append(item)
    return {"entities": unique_entities, "relations": unique_relations}


def extract_offline(text):
    entities = []
    relations = []
    seen_entities = set()
    seen_relations = set()
    for sentence in split_sentences(text):
        result = extract_from_sentence(sentence)
        for item in result["entities"]:
            key = item["name"].lower()
            if key in seen_entities:
                continue
            seen_entities.add(key)
            entities.append(item)
        for item in result["relations"]:
            key = (item["source"].lower(), item["type"], item["target"].lower())
            if key in seen_relations:
                continue
            seen_relations.add(key)
            relations.append(item)
    return {"entities": entities, "relations": relations, "method": "offline-rules"}


EXTRACT_SYSTEM = (
    "You extract a small knowledge graph from text. Reply with JSON only, no prose: "
    '{"entities":[{"name":"...","type":"..."}],'
    '"relations":[{"source":"...","type":"UPPER_SNAKE","target":"...","evidence":"short quote"}]}. '
    "Use entity names exactly as written in the text. Keep it small: at most 6 entities and 6 relations. "
    "Relation types are short verbs like USES, MAINTAINS, STORES, DEPENDS_ON, PART_OF, LEADS, WORKS_AT."
)


def parse_extraction_json(raw):
    """Parse model output defensively. Returns (result, error_or_None)."""
    empty = {"entities": [], "relations": [], "method": "llm"}
    if not isinstance(raw, str) or not raw.strip():
        return empty, "empty model output"
    text = raw.strip()
    # strip markdown fences
    fence = re.search(r"```(?:json)?\s*(.*?)```", text, re.DOTALL | re.IGNORECASE)
    if fence:
        text = fence.group(1).strip()
    payload = None
    decoder = json.JSONDecoder()
    for index, char in enumerate(text):
        if char in "{[":
            try:
                payload, _ = decoder.raw_decode(text, index)
                break
            except Exception:
                continue
    if payload is None:
        return empty, "no JSON object found in model output"
    if isinstance(payload, list):
        payload = {"entities": payload, "relations": []}
    if not isinstance(payload, dict):
        return empty, "JSON root is not an object"

    entities = []
    seen_entities = set()
    raw_entities = payload.get("entities")
    if isinstance(raw_entities, list):
        for item in raw_entities:
            if not isinstance(item, dict):
                continue
            name = item.get("name")
            if not isinstance(name, str):
                continue
            name = re.sub(r"\s+", " ", name).strip()
            if not name or len(name) > 80:
                continue
            key = name.lower()
            if key in seen_entities:
                continue
            seen_entities.add(key)
            entity_type = item.get("type")
            if not isinstance(entity_type, str) or not entity_type.strip():
                entity_type = "entity"
            entities.append({"name": name, "type": entity_type.strip()[:24]})

    relations = []
    seen_relations = set()
    raw_relations = payload.get("relations")
    if isinstance(raw_relations, list):
        for item in raw_relations:
            if not isinstance(item, dict):
                continue
            source = item.get("source")
            target = item.get("target")
            rel_type = item.get("type")
            if not isinstance(source, str) or not isinstance(target, str):
                continue
            source = re.sub(r"\s+", " ", source).strip()
            target = re.sub(r"\s+", " ", target).strip()
            if not source or not target or source.lower() == target.lower():
                continue
            if not isinstance(rel_type, str) or not rel_type.strip():
                rel_type = "RELATED_TO"
            rel_type = re.sub(r"[^A-Za-z0-9]+", "_", rel_type.strip()).strip("_").upper() or "RELATED_TO"
            key = (source.lower(), rel_type, target.lower())
            if key in seen_relations:
                continue
            seen_relations.add(key)
            evidence = item.get("evidence")
            if not isinstance(evidence, str):
                evidence = ""
            evidence = re.sub(r"\s+", " ", evidence).strip()[:240]
            relations.append(
                {
                    "source": source,
                    "type": rel_type,
                    "target": target,
                    "evidence": evidence,
                }
            )
    return {"entities": entities, "relations": relations, "method": "llm"}, None


def extract_with_llm(text, client, max_tokens=260):
    try:
        reply = client.chat(EXTRACT_SYSTEM, "Text:\n" + text, max_tokens=max_tokens)
    except Exception as error:
        return None, "llm call failed: %s" % error, None
    result, error = parse_extraction_json(reply["content"])
    if result["relations"]:
        for item in result["relations"]:
            if not item["evidence"]:
                item["evidence"] = text[:160]
    return result, error, reply
