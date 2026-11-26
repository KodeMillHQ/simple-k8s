# Simple K8S — UI mockup

Static HTML/CSS exploration for a safer, clearer Kubernetes operations dashboard. Open `index.html` in a browser (same folder as `styles.css`). **No React changes** — this is design-only.

## How to navigate

Sidebar labels toggle views via hidden radio inputs (`:checked` + sibling selectors). Start on **Clusters**, switch to **Pods** for the split list/detail pattern, or **Settings** for cluster access.

## Design rationale

### Information hierarchy

- **Persistent top bar** carries cluster context, environment badge, and health pills so API/node/pod posture is visible on every screen.
- **Summary stat cards** on Clusters answer “is this platform healthy?” before users drill into tables.
- **Compact vs comfort density** (top bar) signals that power users can increase data density without cluttering the default junior-friendly layout.

### Junior-safe operations

- Primary actions use solid **accent blue**; destructive flows use **dashed, muted red** controls that stay disabled until a name is typed (see Pods detail footer).
- **Prod** environments use a warm badge (`env-badge--prod`) repeated in the cluster switcher and tables so context mistakes are harder.
- YAML apply copy stresses **preview-first** and policy-gated apply in prod.

### Visual language vs current app

The production UI leans on bright green on near-black. This mockup keeps a **slate dark theme** (`#0a0e14` base) with **cool blue accent** (`#5b9fd4`) and semantic green/amber/red only for status — closer to observability tooling and less “terminal chic.”

**IBM Plex Sans** for UI and **IBM Plex Mono** for Kubernetes names, contexts, and YAML reinforce scanability without monospace fatigue in paragraphs.

### Layout patterns

| Pattern | Where | Intent |
|--------|--------|--------|
| Master–detail split | Pods | Row selection opens an inline panel (drawer on narrow viewports) instead of full-page navigation for quick triage. |
| Grouped sidebar | Global | Operations vs platform vs admin mirrors RBAC mental model. |
| Settings sub-nav | Settings | Cluster access is the default section matching today’s API (`/settings/cluster-access`). |

### Responsive behavior

Below ~1024px the pod detail panel stacks under the table. Below ~768px the sidebar hides (mockup only — a shipped app would use a menu button).

## Implementation notes for engineering

- Replace radio nav with React Router; keep `env-badge` on cluster switcher synced to selected cluster metadata.
- Pod row `selected` state should drive the detail panel; preserve focus trap and Esc-to-close in React.
- Wire density toggle to a CSS class on `main` that adjusts `--density-pad` / `--density-gap`.

## Files

- `index.html` — structure and sample content
- `styles.css` — tokens, layout, view switching, components