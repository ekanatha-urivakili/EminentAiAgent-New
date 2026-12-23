# Plan: React, Vite and TypeScript PWA with an iOS tab bar

**Status, 23 December 2026:** steps 1 to 4 are built and served at `/app/`, next to the classic page (`internal/httpapi/ui.html`, about 5,000 lines without a build step). Step 5 is built too, but not yet tried on a real iPhone. Part of step 6 came early: `/` and `/c/<id>` lead to the app. Nothing in the app opens the classic page any more; it is still at `/?from=app`. Every row of the [feature list](#feature-list) says "New app", so the rest of step 6 can start after a real iPhone was tried.

## Goal

An app you install on the iPhone Home Screen or the Mac Dock. It feels native, keeps every current feature, and still ships as one Go binary.

Not in scope: chatting offline, since the model runs on the server; an App Store app; Tauri.

## Why change

- One file with one script is hard to test and to change safely. New features touch six or more places in it.
- On a phone the only navigation is a drawer, opened from the top corner.
- It cannot be installed: there is no manifest, icon or service worker.

The cost is a build step, a set of npm packages to keep up to date, and a period with two pages.

## Tools

Versions are the current stable releases on 23 December 2026. Pin exact versions in the lock file.

| Package | Version | Use |
| --- | --- | --- |
| `react`, `react-dom` | 19.3 | UI |
| `vite`, `@vitejs/plugin-react` | 8.4, 6.4 | Build. Needs Node 22.12 or later |
| `typescript` | 7.1 | `strict` |
| `vitest`, `@playwright/test` | 5.1, 1.66 | Unit and browser tests, development only |

Deliberately left out:

- **A router and a state library.** There are about eight screens. `useSyncExternalStore` and the History API are enough.
- **A component or CSS framework.** The current design tokens and themes move over as plain CSS.
- **`vite-plugin-pwa` / Workbox.** The service worker below is about 60 lines, and its most important rule is what it must not cache. That is easier to review by hand.

Node runs in a Docker build stage, so nothing new is installed on the host, as with Go today.

## Navigation

### Phone

A tab bar in the iOS 26 style: it floats above the content at the bottom, on a translucent background.

| Tab | Holds |
| --- | --- |
| **Chats** | The list, search, projects; a chat opens on top of it |
| **Create** | Images, styles, GIFs, remix, video and carousels |
| **Agents** | Runs, and approvals that wait for you (badge) |
| **Space** | Files |
| **More** | Dot, Jobs, Mail, Plugins, Logs, Settings |

Rules, following Apple's [tab bar guidance](https://developer.apple.com/design/human-interface-guidelines/tab-bars):

- Tabs only navigate. "New chat" and "Post" are buttons in the content.
- Each tab remembers its position. A tap on the current tab goes back to its first screen.
- The bar shrinks while you scroll down and returns when you scroll up.
- It hides inside a chat while the keyboard is open, so the message box has the space.

### Wide screens

From 860 px on, today's sidebar stays. Both read the same list of destinations.

### Details that make it feel right

| Topic | How |
| --- | --- |
| Home indicator and notch | `viewport-fit=cover`, and padding with `env(safe-area-inset-*)` |
| Material | `backdrop-filter: blur() saturate()`, and a solid color for `prefers-reduced-transparency` and high contrast |
| Movement | View Transitions, off with `prefers-reduced-motion` |
| Touch | Targets of at least 44 × 44 px; inputs at 16 px or more, or iOS zooms in |
| Keyboard | `100dvh` and the `visualViewport` size, not `100vh` |
| Accessibility | `<nav>` with links and `aria-current="page"`, not `role="tablist"`; labels always visible |

It is CSS that resembles the system material. Web pages cannot use the real Liquid Glass.

## Installing and the service worker

- `manifest.webmanifest` with `display: standalone`, an `id`, icons including a maskable one, and an `apple-touch-icon`.
- The service worker keeps **only** the files of the build, named by their hash. `/api/*`, pictures, files and share links always go to the network and are never cached, because they hold private chats. This is the rule in LLD-11 of `ARCHITECTURE.md`.
- Offline, the app opens and says that the Mac cannot be reached.
- A new version waits, and a message offers to reload. It never reloads during a reply.
- Signing out deletes the caches.

**Service workers need `https`, except on `localhost`.** On the Mac nothing changes. An iPhone cannot install a working app from `http://192.168.x.x`. It uses a local certificate at home and a Cloudflare Tunnel elsewhere. [Use EminentAI on your iPhone](phone.md) has the steps. The Railway deployment has `https` as well, but no local engines.

Push notifications ("the GIF is ready", "an agent waits for approval") are possible in installed apps on iOS. They need VAPID keys and send through Apple, so they are a separate decision.

## Code layout

```text
web/
  index.html
  src/
    api/          typed client, SSE and line-stream readers
    state/        store, one file for each area
    markdown/     the current safe renderer, moved over
    shell/        TabBar, Sidebar, routes
    features/     chat, create, agents, space, plugins, settings, auth
    sw.ts
  public/         manifest and icons
internal/webui/   go:embed of web/dist, headers, fallback to index.html
```

- **Go**: the Dockerfile gets a Node stage, and its `dist` is embedded. Hashed files are served as `immutable`, `index.html` and the service worker as `no-cache`.
- **Security policy**: `script-src 'self'` replaces the hash of the inline script, plus `manifest-src` and `worker-src 'self'`. Inline scripts stay forbidden. `src/rules.test.ts` fails on `dangerouslySetInnerHTML`, `innerHTML` and inline styles, so ESLint is not needed.
- **Trust rules stay**: model and user text is rendered as text, and the server enforces every permission.
- **Streaming**: tokens are painted once per frame in the last message only. Finished messages are memoized.
- **API types** are written by hand first. A Go test compares them with real replies, so they cannot drift.

## Steps

Each step is a pull request that can be merged by itself. The app lives at `/app`. Both pages use the same API and session. Three addresses still arrive at the classic page. It passes shared chats (`/#share=`) on to `/app/shared`, finishes the Buffer sign-in at `/connect/buffer` and returns to `/app/plugins`, and shows the form for password links (`/#reset=`). Step 6 has to move these first.

| Step | Result | Done when |
| --- | --- | --- |
| 1. Foundation | Build, embedding, headers, CI, empty shell with tab bar and sidebar | One Go binary serves `/app`; the security policy test passes |
| 2. Sign-in and chat | Sign-in with passkeys, chat list, streaming, branches, attachments | The chat flows pass in Playwright against a separate stack |
| 3. Create | Images, styles, GIFs, remix, video, viewer, Post | Same results as the current page |
| 4. The rest | Agents, Space, Projects, Plugins, Dot, Logs, Settings, sharing, voice, temporary chats | Every row of the feature list is ticked |
| 5. PWA (moved ahead of 3 and 4) | Manifest, icons, service worker, update message, install help | Installed and used on a real iPhone and in the Mac Dock |
| 6. Switch | `/` leads to the new app (done), the old page moves to `/classic` for one release, then goes | No open problem for two weeks |

## Feature list

Step 6 can start when every row says "New app".

| Area | Feature | Where |
| --- | --- | --- |
| Sign-in | Password, code, passkey, new account, reset, sign out | New app |
| Chats | List, search, rename, pin, delete, share link | New app |
| Chat | Streaming, stop, resume, edit, versions, answer again, feedback, copy, model, thinking, attachments, slash commands for text | New app |
| Chat | Pictures, photo changes, styles, GIFs, remix, video | New app |
| Chat | Diagrams (Mermaid and draw.io), looking up earlier messages | New app |
| Carousel | Carousel Studio | Its own page at `/carousel`, opened from Create |
| Chat | Post with Buffer (connecting it is under Plugins) | New app |
| Chat | Temporary chats | New app |
| Chat | Voice input, reading aloud | New app |
| Chats | Projects, archive | New app |
| Shared chat | The public read-only page | New app |
| Agents | Project folder, runs, model picker (Ollama/OpenAI/Claude), approvals | New app |
| Guide & FAQs | Searchable feature guide, copyable/tryable examples, FAQs | New app |
| Space | Project folders for agents; upload, find, use in a chat, delete | New app |
| Dot | Notes, and notes from the app about jobs and approvals | New app |
| Plugins | Connectors, Buffer | New app |
| Jobs | Search, schedule, CV, import, report | New app |
| Mail | Mail from the app to your own address | New app |
| Logs | Problems, sessions, system health, usage | New app |
| Settings | Light and dark, Enter sends, show thinking, picture model | New app |
| Settings | Visual style, voice, instructions, notifications, two-step verification, password, data | New app |

## Tests and limits

- Vitest for the store, the stream readers and the Markdown renderer, including the injection cases that the page is tested with now.
- Playwright in WebKit and Chromium, at 390 × 844 and 1280 × 800, with the fake model.
- By hand on an iPhone: installing, safe areas, keyboard, microphone, passkeys. Emulation does not show these.
- Budgets: JavaScript for the first screen at most 150 KB compressed; no long task over 50 ms while a reply streams.

## Risks

| Risk | Answer |
| --- | --- |
| Something from the current page is lost | The feature list, and `/classic` for one release |
| The service worker keeps an old version or private data | The narrow cache rule with a browser test, and a version that clears its own cache |
| npm supply chain | Few packages, exact versions, `npm ci --ignore-scripts`, audit in CI, no Node in the final image |
| Two pages to maintain | New features go only into the new app from step 3 on |

## Decisions

1. **npm packages and a build step:** yes, with the rows of the table above, plus the type packages for React. A new package needs a new decision.
2. **How the iPhone reaches the app:** a local certificate first, then a Cloudflare Tunnel.
3. **Push notifications:** open. Recommended: decide after the app was used on an iPhone for a while.
