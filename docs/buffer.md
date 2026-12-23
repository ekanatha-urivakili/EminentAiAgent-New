# Post with Buffer

Connect your [Buffer](https://buffer.com) account to send pictures and GIFs from a chat to your social channels. The app talks to Buffer's own MCP server, `https://mcp.buffer.com/mcp`. Every Buffer plan includes it.

## Connect

1. Connect your social channels in Buffer.
2. In EminentAI open **Plugins**, find **Buffer** and press **Connect**.
3. Sign in to Buffer and allow access. You return to EminentAI, and the plugin shows **Connected**.

You need an EminentAI account and `secrets/data_key`, which `host/install.sh` creates. There is no API key to copy.

Use `http://localhost:5210` or an `https` address, in the same browser from start to end. The sign-in is valid for 10 minutes.

## Post

1. Open a picture or GIF in a saved chat and press **Post with Buffer**. The button is there while Buffer is connected, switched on and set to **Ask**.
2. Choose the channel, write the text, and add the other pictures of the message if you want them.
3. **Save as a draft** (the default) puts it in Buffer for you to check. **Add to the queue** lets Buffer publish it at the next free time of that channel.

| Network | Note |
| --- | --- |
| Instagram | Needs a picture. For a personal account Buffer sends a reminder to your phone and you publish it yourself. |
| YouTube, Pinterest | Not supported from here: they need details that this dialog does not ask for. |

A post can have up to 10 pictures and 5,000 characters. Networks have lower limits of their own; when Buffer refuses a post, the dialog shows its reason.

## What it can and cannot do

- **Nothing is sent until you press the button.** No model and no agent can reach Buffer.
- Set the plugin to **Read-only** or **Blocked**, or switch it off, and the server refuses to post.
- The access is encrypted with `secrets/data_key` and never logged. The Logs page records that you posted, not what.
- Pictures are uploaded only when you post. Buffer deletes uploads that belong to no post after 7 days.

**Disconnect** makes this app forget its access. To withdraw the permission at Buffer too, open Buffer → Settings → API → Active Integrations.

## If something goes wrong

| Message | What to do |
| --- | --- |
| Buffer is not connected | Press **Connect** again. The access expired or was removed at Buffer. |
| This sign-in has expired or was started somewhere else | Start again with **Connect**, and stay in one browser and address. |
| Buffer's request limit is reached | Wait. The limits belong to your Buffer plan and are shared with your other Buffer integrations. |
| Buffer needs secrets/data_key | Run `bash host/install.sh`, then restart. |

Buffer's documentation: [MCP server](https://developers.buffer.com/guides/integrations/mcp.html).
