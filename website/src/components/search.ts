type Entry = { title: string; section: string; href: string; text: string; code: string };

const dialog = document.querySelector<HTMLDialogElement>("#search")!;
const input = dialog.querySelector("input")!;
const list = dialog.querySelector("ul")!;
const searchStatus = dialog.querySelector(".search-status")!;
let entries: Entry[] | undefined;
let selected = 0;

function select(index: number) {
  if (!list.children.length) {
    input.removeAttribute("aria-activedescendant");
    return;
  }
  selected = (index + list.children.length) % list.children.length;
  for (const [i, item] of Array.from(list.children).entries()) {
    item.classList.toggle("current", i === selected);
    if (i === selected) {
      input.setAttribute("aria-activedescendant", item.firstElementChild!.id);
      item.scrollIntoView({ block: "nearest" });
    }
  }
}

function snippet(source: string, word: string) {
  // Keep the description of a matched setting separate from adjacent table rows.
  const line = source.split("\n").find((row) => row.toLowerCase().includes(word))!.trim();
  const excerpt = document.createElement("span");
  const index = line.toLowerCase().indexOf(word);
  const start = index > 35 ? Math.min(index, line.indexOf(" ", index - 35) + 1) : 0;
  const end = index + word.length + 86;
  const match = document.createElement("mark");
  match.textContent = line.slice(index, index + word.length);
  excerpt.append(
    (start ? "…" : "") + line.slice(start, index),
    match,
    line.slice(index + word.length, end) + (end < line.length ? "…" : ""),
  );
  return excerpt;
}

function showResults() {
  if (!entries) return;
  const query = input.value.toLowerCase().trim().replace(/\bcsharp\b/g, "c#");
  const terms = query.split(/\s+/).filter(Boolean);
  const matches = entries.map((entry) => {
    const names = [entry.title, entry.section, entry.text, entry.code].map((s) => s.toLowerCase());
    const ranks = terms.map((word) => names.findIndex((s) => s.includes(word)));
    const exact = query && (names[1] || names[0]) === query;
    const score = ranks.includes(-1) ? 0 : ranks.reduce((sum, rank) => sum + [6, 5, 3, 1][rank], exact ? 20 : 1);
    const word = terms[ranks.findIndex((rank) => rank >= 2)];
    return { entry, score, word };
  }).filter(({ entry, score }) => score && (terms.length || !entry.section))
    .sort((a, b) => b.score - a.score);
  searchStatus.textContent = !terms.length ? "Browse documentation" : matches.length
    ? `${matches.length} result${matches.length === 1 ? "" : "s"}`
    : "No results. Try a command, flag, or configuration key.";
  list.replaceChildren();
  for (const { entry, word } of matches) {
    const li = document.createElement("li");
    const link = document.createElement("a");
    const detail = document.createElement("span");
    link.href = entry.href;
    link.id = "result-" + list.childElementCount;
    link.textContent = entry.section || entry.title;
    detail.textContent = entry.section ? entry.title : entry.text.split(". ")[0];
    link.append(detail);
    if (word) link.append(snippet(entry.text.toLowerCase().includes(word) ? entry.text : entry.code, word));
    li.append(link);
    list.append(li);
  }
  select(0);
}

async function openSearch() {
  dialog.showModal();
  input.value = "";
  input.focus();
  if (!entries) {
    searchStatus.textContent = "Loading documentation…";
    try {
      const response = await fetch("/search.json");
      if (!response.ok) throw new Error();
      entries = await response.json();
    } catch {
      searchStatus.textContent = "Search is unavailable. Reopen to retry or browse Documentation.";
      return;
    }
  }
  showResults();
}

for (const trigger of document.querySelectorAll("[data-search]")) {
  trigger.addEventListener("click", openSearch);
}
document.addEventListener("keydown", (event) => {
  const target = event.target as HTMLElement;
  if (dialog.open || target.closest("input,textarea,select,[contenteditable]")) return;
  if (event.key === "/" || ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k")) {
    event.preventDefault();
    openSearch();
  }
});
input.addEventListener("input", showResults);
input.addEventListener("keydown", (event) => {
  if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    event.preventDefault();
    select(selected + (event.key === "ArrowDown" ? 1 : -1));
  } else if (event.key === "Enter") {
    event.preventDefault();
    list.children[selected]?.querySelector("a")?.click();
  }
});
dialog.addEventListener("click", (event) => {
  if (event.target === dialog || (event.target as Element).closest("a")) dialog.close();
});
