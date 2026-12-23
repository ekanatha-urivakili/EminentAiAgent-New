# Use EminentAI on your iPhone

There are two ways to reach the app from a phone. You can use both.

| | At home | Anywhere |
| --- | --- | --- |
| How | `https` on your own Wi-Fi, with a certificate made on your Mac | A Cloudflare Tunnel |
| Address | `https://<name of your Mac>.local:5443/app/` | `https://chat.example.com/app/` |
| Needs | A profile on each phone | A Cloudflare account and a domain that it manages |
| Who can read the traffic | Only your devices | Also Cloudflare, which decrypts it on the way |

The Mac has to be awake and running the app. Chats, pictures and models stay on it.

## At home, with a local certificate

1. On the Mac, run:

   ```bash
   bash host/https.sh
   ./.start.sh --build
   ```

   macOS asks for your password once, to trust the new certificate authority. If it asks whether Docker may accept incoming connections, allow it.

2. Send `secrets/tls/ca.crt` to the iPhone with AirDrop. The script shows it in Finder. Send only this file: `ca.key` next to it is secret.
3. On the iPhone, open **Settings → General → VPN & Device Management**, choose **EminentAI Local CA** and tap **Install**.
4. Open **Settings → General → About → Certificate Trust Settings** and turn on **EminentAI Local CA**. Without this step Safari says that the connection is not private.
5. On the same Wi-Fi, open the address in Safari. Tap **Share → Add to Home Screen**, keep **Open as Web App** on, and tap **Add**.
6. Open the new icon and sign in. The installed app has its own session.

The authority can only sign certificates for this one Mac's name. A certificate for any other site, or for an IP address, is refused, even if someone copies the key. The server certificate lasts 397 days, and `./.start.sh` replaces it in the last 30.

Every device on your Wi-Fi can now open the sign-in page. New accounts therefore need the `SETUP_TOKEN` from `.env`, which the script creates. Existing accounts sign in as before.

To stop, run `bash host/https.sh off` and then `./.start.sh`, and remove the profile from the iPhone.

## Anywhere, with a Cloudflare Tunnel

The tunnel connects from your Mac to Cloudflare, so no port is opened on your router.

**Before you start:** Cloudflare decrypts the traffic and could read your chats. If they must stay between your devices, use the address at home only.

1. In the [Cloudflare dashboard](https://dash.cloudflare.com), create a tunnel of the type **Cloudflared**. When it shows an install command, copy it, but do not run it.
2. In the tunnel, add a published application: your address, for example `chat.example.com`, with the service `http://gateway:8080`. Add nothing else to this tunnel.
3. **Do this before you start the tunnel.** Add an Access application for the same address, with a policy that allows only your own email address. Strangers then never reach the sign-in page of the app.
4. On the Mac, run this and paste the command from step 1 when it asks. It keeps only the token:

   ```bash
   bash host/tunnel.sh https://chat.example.com
   ./.start.sh --build
   ```

5. On the iPhone, open `https://chat.example.com/app/`, pass the Access check, and add the app to the Home Screen as above.

Turn on [two-step verification](../README.md#two-step-verification) too, as this address is on the internet.

A quick tunnel (`trycloudflare.com`) does not work: it does not support Server-Sent Events, which carry a reply while it is written.

When the Access session ends, the app cannot reach the Mac until you pass the check again. Close the app and open it again to get there. A longer session duration in the Access application makes this rarer.

To stop, run `bash host/tunnel.sh off` and delete the tunnel in the dashboard.

## Good to know

- **Each address is separate.** You sign in on each one, and a passkey works only on the address where you created it.
- **Links in reset emails** lead to `localhost`, so open them on the Mac.
- **Chatting needs the Mac.** Without a connection the app opens and says so. Nothing private is stored for offline use.
- Create, Agents, Space, Dot, Plugins and Logs still open in the classic page.

## When it does not work

| What you see | What to do |
| --- | --- |
| "This connection is not private" | Do step 4 of the certificate setup. |
| Safari cannot find the server | Use the same Wi-Fi and turn off a VPN. Guest networks often block devices from each other. |
| The page loads on the Mac but not on the phone | Allow Docker in **System Settings → Network → Firewall**. |
| Error 502 or 1033 from Cloudflare | Run `docker compose -f compose.yaml -f compose.tunnel.yaml logs cloudflared`. "Provided Tunnel token is not valid" means that you should run `host/tunnel.sh` again. |
| "New accounts need the setup token" | It is `SETUP_TOKEN` in `.env` on the Mac. |

**The Mac has another name:** the certificate is for the old one. Delete `secrets/tls`, run `bash host/https.sh` again, and install the new `ca.crt` on the phone in place of the old profile.
