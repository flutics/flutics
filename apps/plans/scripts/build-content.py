#!/usr/bin/env python3
"""Generate src/content.ts from plans/*.html.

The HTML under plans/ stays the source of truth. This script extracts the
plans, their sections, the roadmap items, the item sections (PR-01, DS-1, ...)
and the decision log into a typed module the app renders.

    python3 apps/plans/scripts/build-content.py
    python3 apps/plans/scripts/build-content.py --check   # exit 1 if stale
"""

from __future__ import annotations

import html
import json
import re
import sys
from html.parser import HTMLParser
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
PLANS = ROOT / "plans"
OUT = Path(__file__).resolve().parents[1] / "src" / "content.ts"

VOID = {"br", "img", "meta", "link", "input", "hr", "source", "wbr"}


class Node:
    __slots__ = ("tag", "attrs", "children")

    def __init__(self, tag: str, attrs: dict[str, str]):
        self.tag = tag
        self.attrs = attrs
        self.children: list[Node | str] = []

    def classes(self) -> list[str]:
        return (self.attrs.get("class") or "").split()

    def text(self) -> str:
        out = []
        for c in self.children:
            out.append(c if isinstance(c, str) else c.text())
        return "".join(out)


class Tree(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.root = Node("root", {})
        self.stack = [self.root]

    def handle_starttag(self, tag, attrs):
        node = Node(tag, {k: v or "" for k, v in attrs})
        self.stack[-1].children.append(node)
        if tag not in VOID:
            self.stack.append(node)

    def handle_endtag(self, tag):
        for i in range(len(self.stack) - 1, 0, -1):
            if self.stack[i].tag == tag:
                del self.stack[i:]
                return

    def handle_data(self, data):
        self.stack[-1].children.append(data)


def parse(fragment: str) -> Node:
    t = Tree()
    t.feed(fragment)
    t.close()
    return t.root


def walk(node: Node):
    for c in node.children:
        if isinstance(c, Node):
            yield c
            yield from walk(c)


def find_all(node: Node, pred) -> list[Node]:
    return [n for n in walk(node) if pred(n)]


def first(node: Node, pred):
    for n in walk(node):
        if pred(n):
            return n
    return None


def squash(s: str) -> str:
    return re.sub(r"\s+", " ", s).strip()


def inline(node: Node, *, skip_tag_spans: bool = False, plain_links: bool = False) -> str:
    """Inline HTML -> the small markdown subset the app renders."""
    out: list[str] = []
    for c in node.children:
        if isinstance(c, str):
            out.append(c)
            continue
        tag = c.tag
        if skip_tag_spans and tag == "span" and "tag" in c.classes():
            continue
        if tag in ("code", "kbd", "samp"):
            out.append("`" + squash(c.text()) + "`")
        elif tag == "a":
            label = inline(c, skip_tag_spans=skip_tag_spans, plain_links=True)
            href = c.attrs.get("href", "")
            if plain_links or not href or not label:
                out.append(label)
            else:
                out.append(f"[{label}]({href})")
        elif tag in ("strong", "b"):
            out.append("**" + inline(c).strip() + "**")
        elif tag in ("em", "i"):
            out.append("*" + inline(c).strip() + "*")
        elif tag == "br":
            out.append(" ")
        else:
            out.append(inline(c, skip_tag_spans=skip_tag_spans, plain_links=plain_links))
    text = "".join(out)
    text = re.sub(r"[ \t\r\n]+", " ", text)
    text = re.sub(r" +([.,;:])", r"\1", text)
    return text.strip()


def text_outside_tags(node: Node) -> bool:
    for c in node.children:
        if isinstance(c, str) and c.strip():
            return True
        if isinstance(c, Node) and not (c.tag == "span" and "tag" in c.classes()):
            if text_outside_tags(c):
                return True
    return False


def cell_text(cell: Node) -> str:
    # A cell that carries real text plus a status tag (the item tables) keeps the
    # text and drops the tag; a cell that is only tags keeps the first one (the
    # phase column), so "P0 Done" becomes "P0".
    if text_outside_tags(cell):
        return inline(cell, skip_tag_spans=True)
    tags = [squash(t.text()) for t in find_all(cell, lambda n: n.tag == "span" and "tag" in n.classes())]
    return tags[0] if tags else inline(cell)


def table_block(node: Node) -> dict:
    head: list[str] = []
    rows: list[list[str]] = []
    thead = first(node, lambda n: n.tag == "thead")
    if thead:
        tr = first(thead, lambda n: n.tag == "tr")
        if tr:
            head = [cell_text(c) for c in tr.children if isinstance(c, Node) and c.tag in ("th", "td")]
    body = first(node, lambda n: n.tag == "tbody") or node
    for tr in find_all(body, lambda n: n.tag == "tr"):
        cells = [cell_text(c) for c in tr.children if isinstance(c, Node) and c.tag in ("th", "td")]
        if cells:
            rows.append(cells)
    if not head and rows:
        head, rows = rows[0], rows[1:]
    return {"t": "table", "head": head, "rows": rows}


def blocks(nodes: list[Node]) -> list[dict]:
    out: list[dict] = []
    for n in nodes:
        if n.tag in ("script", "style", "nav", "header"):
            continue
        cls = n.classes()
        if "facts" in cls or "meta" in cls or "toc" in cls:
            continue
        if n.tag == "section" and "item" in cls:
            continue  # extracted as items
        if n.tag in ("p", "h3", "h4", "h5"):
            md = inline(n)
            if md:
                out.append({"t": "h", "level": int(n.tag[1]), "md": md} if n.tag != "p" else {"t": "p", "md": md})
        elif n.tag in ("ul", "ol"):
            items = [inline(li) for li in n.children if isinstance(li, Node) and li.tag == "li"]
            items = [i for i in items if i]
            if items:
                out.append({"t": "ul" if n.tag == "ul" else "ol", "items": items})
        elif n.tag == "table":
            out.append(table_block(n))
        elif n.tag == "pre":
            out.append({"t": "pre", "text": n.text().strip("\n")})
        elif n.tag == "dl":
            pairs = []
            term = None
            for c in n.children:
                if not isinstance(c, Node):
                    continue
                if c.tag == "dt":
                    term = inline(c)
                elif c.tag == "dd" and term is not None:
                    kids = [x for x in c.children if isinstance(x, Node)]
                    if len(kids) == 1 and kids[0].tag in ("ul", "ol", "table", "pre"):
                        val: object = blocks(kids)
                    else:
                        val = inline(c)
                    pairs.append({"term": term, "def": val})
                    term = None
            if pairs:
                out.append({"t": "dl", "items": pairs})
        elif n.tag in ("div", "section", "article", "main", "body", "root"):
            out.extend(blocks([c for c in n.children if isinstance(c, Node)]))
    return out


def tag_text(node: Node, cls: str) -> str:
    found = find_all(node, lambda n: n.tag == "span" and cls in n.classes())
    return squash(found[0].text()) if found else ""


STATUS = {"done": "done", "progress": "in_progress", "next": "next", "deferred": "deferred"}


def slugify(text: str) -> str:
    text = html.unescape(re.sub(r"<[^>]+>", "", text)).lower()
    text = re.sub(r"[^a-z0-9]+", "-", text).strip("-")
    return text or "section"


def plan_index() -> list[dict]:
    s = (PLANS / "index.html").read_text()
    rows = []
    for tr in re.findall(r"<tr>(.*?)</tr>", s, re.S):
        cells = re.findall(r"<td[^>]*>(.*?)</td>", tr, re.S)
        if len(cells) < 3:
            continue
        link = re.search(r'<a [^>]*href="([^"]+)"', cells[0])
        if not link or link.group(1).startswith("../"):
            continue
        href = link.group(1)
        slug = href.split("#")[0].removesuffix(".html")
        status_m = re.search(r'class="tag (done|progress|next|deferred)"', cells[1])
        status = STATUS.get(status_m.group(1), "next") if status_m else "next"
        rows.append(
            {
                "slug": slug,
                "href": href,
                "title": html.unescape(squash(re.sub(r"<[^>]+>", "", cells[0]))),
                "status": status,
                "summary": inline(parse(cells[2])),
            }
        )
    # A page can appear twice (e.g. "MVP platform" links to roadmap.html#done).
    # The row for the page itself wins over the anchor-specific row.
    out: dict[str, dict] = {}
    for r in rows:
        if r["slug"] not in out or "#" not in r["href"]:
            out[r["slug"]] = r
    return list(out.values())


def page_meta(slug: str) -> tuple[str, str | None]:
    s = (PLANS / f"{slug}.html").read_text()
    lead = re.search(r'<p class="lead">(.*?)</p>', s, re.S)
    updated = re.search(r"Updated\s+(\d{4}-\d{2}-\d{2})", s)
    return (inline(parse(lead.group(1))) if lead else "", updated.group(1) if updated else None)


def sections(slug: str) -> list[dict]:
    s = (PLANS / f"{slug}.html").read_text()
    parts = re.split(r"<h2([^>]*)>(.*?)</h2>", s, flags=re.S)
    out = []
    for i in range(1, len(parts), 3):
        attrs, raw_heading, body_html = parts[i], parts[i + 1], parts[i + 2]
        id_m = re.search(r'id="([^"]+)"', attrs)
        heading = squash(re.sub(r'<a class="anchor".*?</a>', "", raw_heading, flags=re.S))
        heading = html.unescape(squash(re.sub(r"<[^>]+>", "", heading))).removesuffix("#").strip()
        anchor = id_m.group(1) if id_m else slugify(heading)
        body = parse(body_html)
        out.append({"anchor": anchor, "heading": heading, "blocks": blocks([c for c in body.children if isinstance(c, Node)])})
    return out


def top_lists(node: Node) -> list[Node]:
    """Lists that are not nested inside another list item."""
    out: list[Node] = []

    def visit(n: Node, inside_li: bool) -> None:
        for c in n.children:
            if not isinstance(c, Node):
                continue
            if c.tag in ("ul", "ol"):
                if not inside_li:
                    out.append(c)
                visit(c, True)
            else:
                visit(c, inside_li or c.tag == "li")

    visit(node, False)
    return out


def item_sections(slug: str, anchors: list[str]) -> list[dict]:
    s = (PLANS / f"{slug}.html").read_text()
    parts = re.split(r"<h2([^>]*)>(.*?)</h2>", s, flags=re.S)
    out = []
    for i in range(1, len(parts), 3):
        id_m = re.search(r'id="([^"]+)"', parts[i])
        heading = html.unescape(squash(re.sub(r"<[^>]+>", "", parts[i + 1])))
        anchor = id_m.group(1) if id_m else slugify(heading)
        body = parse(parts[i + 2])
        for sec in find_all(body, lambda n: n.tag == "section" and "item" in n.classes()):
            h3 = first(sec, lambda n: n.tag == "h3")
            if not h3:
                continue
            key_node = first(h3, lambda n: n.tag == "span" and "id" in n.classes())
            key = squash(key_node.text()) if key_node else ""
            title = squash(h3.text())
            if key and title.startswith(key):
                title = title[len(key):].strip()
            facts = first(sec, lambda n: "facts" in n.classes())
            tags = [squash(t.text()) for t in find_all(facts, lambda n: "tag" in n.classes())] if facts else []
            effort = ""
            if facts:
                for span in find_all(facts, lambda n: n.tag == "span" and "tag" not in n.classes()):
                    text = squash(span.text())
                    if text.startswith("Effort"):
                        effort = text.removeprefix("Effort").strip()
                        break
            priority = next((t for t in tags if re.fullmatch(r"P[0-2]", t)), "")
            if any(t.startswith("Done") for t in tags):
                status = "done"
            elif any(t.startswith("Partly done") for t in tags):
                status = "in_progress"
            else:
                status = "next"
            rest = [c for c in sec.children if isinstance(c, Node) and c.tag != "h3" and "facts" not in c.classes()]
            out.append(
                {
                    "key": key or None,
                    "title": title,
                    "status": status,
                    "priority": priority,
                    "effort": effort,
                    "anchor": anchor,
                    "blocks": blocks(rest),
                }
            )
    return out


def roadmap_items() -> list[dict]:
    s = (PLANS / "roadmap.html").read_text()
    out = []
    for anchor, status in (("done", "done"), ("next", "next"), ("deferred", "deferred")):
        m = re.search(rf'<h2 id="{anchor}".*?</h2>(.*?)(?=<h2 id=|</main>)', s, re.S)
        if not m:
            continue
        body = parse(m.group(1))
        for ul in top_lists(body):
            for li in [c for c in ul.children if isinstance(c, Node) and c.tag == "li"]:
                title = inline(li, skip_tag_spans=True, plain_links=True)
                if not title:
                    continue
                tags = [squash(t.text()) for t in find_all(li, lambda n: "tag" in n.classes())]
                key = next((t for t in tags if re.fullmatch(r"(PR-\d{2}|P[0-2])", t)), None)
                href = None
                for a in find_all(li, lambda n: n.tag == "a" and n.attrs.get("href")):
                    h = a.attrs["href"]
                    if not h.startswith("#"):
                        href = h
                        break
                out.append(
                    {
                        "key": key,
                        "title": title,
                        "status": status,
                        "priority": key if key and key.startswith("P") else "",
                        "effort": "",
                        "anchor": anchor,
                        "blocks": [],
                        "link": href,
                    }
                )
    return out


def decisions() -> list[dict]:
    s = (PLANS / "roadmap.html").read_text()
    m = re.search(r'<h2 id="decisions".*?</h2>(.*?)(?=<h2 id=|</main>)', s, re.S)
    if not m:
        return []
    body = parse(m.group(1))
    out = []
    for tr in find_all(body, lambda n: n.tag == "tr"):
        cells = [c for c in tr.children if isinstance(c, Node) and c.tag == "td"]
        if len(cells) < 2:
            continue
        date = squash(cells[0].text())
        text = inline(cells[1])
        if not re.fullmatch(r"\d{4}-\d{2}-\d{2}", date):
            continue
        out.append({"date": date, "text": text})
    return out


def main() -> None:
    index = plan_index()
    plans = []
    for row in index:
        lead, updated = page_meta(row["slug"])
        plans.append(
            {
                **row,
                "lead": lead,
                "updated": updated,
                "sections": sections(row["slug"]),
                "items": item_sections(row["slug"], [s["anchor"] for s in sections(row["slug"])]),
            }
        )

    # Roadmap list items belong to the roadmap plan.
    roadmap = next((p for p in plans if p["slug"] == "roadmap"), None)
    if roadmap is not None:
        roadmap["items"] = roadmap_items() + roadmap["items"]

    content = {"plans": plans, "decisions": decisions()}

    body = json.dumps(content, ensure_ascii=False, separators=(",", ":"))
    text = (
        "// Generated from plans/*.html by scripts/build-content.py. Do not edit by hand.\n"
        "/* eslint-disable */\n"
        "export type Seg = string;\n"
        "export type Block =\n"
        "  | { t: 'p'; md: string }\n"
        "  | { t: 'h'; level: number; md: string }\n"
        "  | { t: 'ul'; items: string[] }\n"
        "  | { t: 'ol'; items: string[] }\n"
        "  | { t: 'table'; head: string[]; rows: string[][] }\n"
        "  | { t: 'pre'; text: string }\n"
        "  | { t: 'dl'; items: { term: string; def: string | Block[] }[] };\n"
        "export type PlanItem = {\n"
        "  key: string | null; title: string; status: PlanStatus; priority: string;\n"
        "  effort: string; anchor: string; blocks: Block[]; link?: string | null;\n"
        "};\n"
        "export type PlanSection = { anchor: string; heading: string; blocks: Block[] };\n"
        "export type PlanStatus = 'done' | 'in_progress' | 'next' | 'deferred';\n"
        "export type Plan = {\n"
        "  slug: string; href: string; title: string; status: PlanStatus; summary: string;\n"
        "  lead: string; updated: string | null; sections: PlanSection[]; items: PlanItem[];\n"
        "};\n"
        f"export const PLANS: Plan[] = {body_plans(plans)};\n"
        f"export const DECISIONS = {json.dumps(content['decisions'], ensure_ascii=False, separators=(',', ':'))} as const;\n"
    )

    if "--check" in sys.argv[1:]:
        current = OUT.read_text() if OUT.exists() else ""
        if current == text:
            print(f"{OUT} is up to date ({len(plans)} plans, {len(content['decisions'])} decisions)")
            return
        print(f"{OUT} is stale: run python3 apps/plans/scripts/build-content.py", file=sys.stderr)
        raise SystemExit(1)

    OUT.parent.mkdir(parents=True, exist_ok=True)
    OUT.write_text(text)
    print(f"wrote {OUT} ({OUT.stat().st_size} bytes), {len(plans)} plans, {len(content['decisions'])} decisions")


def body_plans(plans: list[dict]) -> str:
    # Keep the generated module one statement per plan so diffs stay readable.
    parts = []
    for p in plans:
        parts.append(json.dumps(p, ensure_ascii=False, separators=(",", ":")))
    return "[\n" + ",\n".join(parts) + "\n]"


if __name__ == "__main__":
    main()
