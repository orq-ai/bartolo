const menu = document.querySelector<HTMLButtonElement>(".mobile-menu")!;
const sidebar = document.querySelector<HTMLElement>(".sidebar")!;
const dropdown = document.querySelector<HTMLDetailsElement>(".dropdown")!;

function toggleMenu(open: boolean) {
  if (open) {
    const bottom = document.querySelector(".header")!.getBoundingClientRect().bottom;
    sidebar.style.setProperty("--menu-top", `${bottom}px`);
  }
  sidebar.classList.toggle("visible", open);
  menu.setAttribute("aria-expanded", String(open));
  menu.setAttribute("aria-label", open ? "Close navigation" : "Open navigation");
}
menu.addEventListener("click", () => toggleMenu(!sidebar.classList.contains("visible")));
window.matchMedia("(max-width: 900px)").addEventListener("change", () => toggleMenu(false));
sidebar.addEventListener("focusout", (event) => {
  const next = event.relatedTarget;
  if (next instanceof Element && next !== menu && !sidebar.contains(next)) toggleMenu(false);
});
document.addEventListener("click", (event) => {
  const target = event.target as Element;
  if (!dropdown.contains(target) || target.closest("a")) dropdown.open = false;
  if (!menu.contains(target) && (!sidebar.contains(target) || target.closest("a"))) toggleMenu(false);
});
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    if (dropdown.open) dropdown.querySelector("summary")?.focus();
    if (sidebar.classList.contains("visible")) menu.focus();
    dropdown.open = false;
    toggleMenu(false);
  }
  if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || event.repeat ||
    document.querySelector("dialog[open]") || (event.target as Element).closest("input,textarea,select,[contenteditable]")) return;
  if (event.key === "g" || event.key === "d") {
    document.querySelector<HTMLAnchorElement>(`.hero a[aria-keyshortcuts="${event.key.toUpperCase()}"]`)?.click();
  }
});

const links = Array.from(document.querySelectorAll<HTMLAnchorElement>(".outline nav a"));
const sections = links.map((link) => document.getElementById(decodeURIComponent(link.hash.slice(1))));
let current = -1;
function markSection() {
  let index = 0;
  sections.forEach((section, i) => {
    if (section && section.getBoundingClientRect().top <= 130) index = i;
  });
  if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 2) index = sections.length - 1;
  if (index === current) return;
  links[current]?.removeAttribute("aria-current");
  links[index]?.setAttribute("aria-current", "location");
  current = index;
}
window.addEventListener("scroll", markSection, { passive: true });
window.addEventListener("resize", markSection);
markSection();

const template = document.querySelector<HTMLTemplateElement>("#copy-template")!;
const feedback = document.querySelector("#copy-status")!;
async function copy(button: HTMLButtonElement, value: string) {
  if (button.dataset.state) return;
  const label = button.getAttribute("aria-label") ?? button.textContent.trim();
  try {
    await navigator.clipboard.writeText(value.trimEnd());
    button.dataset.state = "copied";
    button.setAttribute("aria-label", "Copied");
    feedback.textContent = "Copied to clipboard";
  } catch {
    button.dataset.state = "error";
    button.setAttribute("aria-label", "Copy failed");
    feedback.textContent = "Clipboard unavailable. Select the text to copy it.";
  }
  window.setTimeout(() => {
    delete button.dataset.state;
    button.setAttribute("aria-label", label);
    feedback.textContent = "";
  }, 2000);
}

for (const pre of document.querySelectorAll("pre")) {
  // Keep the downloadable quickstart files usable on a local preview before deployment.
  if (["localhost", "127.0.0.1", "[::1]"].includes(location.hostname)) {
    const text = document.createTreeWalker(pre, NodeFilter.SHOW_TEXT);
    while (text.nextNode()) {
      const token = text.currentNode as Text;
      token.data = token.data.replaceAll("https://withbartolo.dev/", location.origin + "/");
    }
  }
  const container = document.createElement("div");
  container.className = "code-block";
  const button = template.content.firstElementChild!.cloneNode(true) as HTMLButtonElement;
  button.addEventListener("click", () => copy(button, pre.textContent));
  pre.replaceWith(container);
  container.append(pre, button);
}
for (const trigger of document.querySelectorAll<HTMLButtonElement>("[data-copy]")) {
  trigger.addEventListener("click", () => copy(trigger, trigger.dataset.copy!));
}
