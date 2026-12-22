# Instagram Carousel Studio

Open **+ → Instagram carousel** or **Settings → Carousel Studio** in EminentAI, or visit `http://localhost:5210/carousel`.

If that address shows `404 page not found`, the running gateway was built before this page existed. Rebuild it with `docker compose up -d --build gateway`.

1. For original content, choose **My brief or source notes**, select a local Ollama model and choose 2–6 slides. In the brief, specify the topic, audience, language and the facts or examples to include. For a social post you have already found, paste your notes and add its reference link.
2. Choose **Generate draft** or start with blank slides. Edit titles and body text in the slide editor.
3. Switch between **Editorial**, **Lined notebook**, **Midnight** and **Minimal**. Adjust the background and accent colors. The browser saves the last used theme and colors for the next visit.
4. Choose **Prepare PNG downloads**, download the numbered slides and upload them in order. **Copy caption & sources** collects the slide copy and original links.

All slides export at 1080 × 1350 (4:5). The browser draws the text and backgrounds directly. Model inference runs only when you request a draft from a brief. Changing the look uses the current copy and takes no model calls. Keep this page open while editing, since drafts live in the page until you export.

## Current news and social topics

| Source | How to use it | What the draft contains |
| --- | --- | --- |
| **Trending news** | Select **Google Trends** and click **Fetch and draft**. | Current topics from Google's regional Trending Now RSS feed, one linked publisher headline per topic. |
| **X trends** | Configure read access below, select **X trends** and click **Fetch and draft**. | Current topics from X's location endpoint, with a search link for each. These represent activity on X. |
| **Instagram posts** | Use **My brief or source notes**, add your observations and the Instagram post URL. | A draft from your notes with the reference attached. Automatic account or hashtag discovery requires a separately configured Instagram data source. |

The live flows draft on demand and use the selected theme. Google and X requests are made only when selected. A source may return fewer slides than requested when fewer usable results are available.

Set the following in the gateway's environment. With Docker Compose, set them in the local `.env` and recreate the gateway to apply them.

```dotenv
CAROUSEL_NEWS_REGION=GB
CAROUSEL_X_WOEID=
CAROUSEL_X_BEARER_TOKEN=
```

`CAROUSEL_NEWS_REGION` is the Google Trends country code. For X, use the WOEID from the X API's Trend Locations list and a bearer token with Trends access. Keep the token in the gateway environment. [Google Trends Trending Now](https://support.google.com/trends/answer/3076011) · [X Trends by location](https://docs.x.com/x-api/trends/get-trends-by-woeid)

If you later want to curate many publisher feeds, [Miniflux](https://github.com/miniflux/v2) is an open-source RSS reader with an API. For on-demand topical web search, [SearXNG](https://docs.searxng.org/dev/search_api.html) exposes a JSON search API. This version runs without either service.
