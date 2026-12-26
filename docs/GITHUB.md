# Connecting GitHub

With a GitHub App, people sign in with GitHub and choose which repositories RepoMind may read. Without
one, there is no sign-in and only local repositories work.

## 1. Create the app

Open <https://github.com/settings/apps/new> and enter:

| Field | Value |
| --- | --- |
| GitHub App name | Any free name |
| Homepage URL | The address of your project on GitHub |
| Callback URL | `http://localhost:8080/api/v1/auth/github/callback` |
| Expire user authorization tokens | On |
| Webhook > Active | Off, unless you follow step 5 |
| Repository permissions > Contents | Read-only |
| Where can this app be installed? | "Only on this account" for a private server; "Any account" for a team |

Leave every other permission at "No access". Then choose **Generate a new client secret** and
**Generate a private key**. The key is downloaded as a file.

## 2. Store the key

The containers do not run as your user, so the file must be readable for others. Its directory keeps
other users of the computer out. On Linux:

```bash
mkdir -p ~/.config/repomind
mv ~/Downloads/*.private-key.pem ~/.config/repomind/github-app.pem
chmod 700 ~/.config/repomind
chmod 644 ~/.config/repomind/github-app.pem
```

On Windows, move it to a directory in your user folder. No permissions need to change.

Never put the key into the repository or send it to anyone.

## 3. Fill in `.env`

```ini
REPOMIND_GITHUB_APP_ID=123456
REPOMIND_GITHUB_CLIENT_ID=...
REPOMIND_GITHUB_CLIENT_SECRET=...
REPOMIND_GITHUB_PRIVATE_KEY_FILE=/home/you/.config/repomind/github-app.pem
```

On Windows, write the path with forward slashes: `C:/Users/you/repomind/github-app.pem`.

If you open RepoMind at another address than `http://localhost:8080`, set `REPOMIND_PUBLIC_URL`. The
callback URL of the app must start with exactly this address; `localhost` and `127.0.0.1` differ.

## 4. Start and sign in

Run `docker compose up -d --build --wait` and open the dashboard. **Sign in yourself first**: the first
account takes over everything that was indexed before, and only it can add directories of the server.
Everyone else gets an empty workspace of their own.

Open the repository field and choose **Choose repositories on GitHub** to install the app. Public
repositories work without that: paste their address.

## 5. Index again after a push (optional)

GitHub must be able to reach your server, so this does not work for a server on your own computer.
In the settings of the app, turn the webhook on, enter `https://your-address/api/v1/github/webhook` and
a long random secret, and subscribe to **Push**. Put the same secret into
`REPOMIND_GITHUB_WEBHOOK_SECRET`.

## Problems

| Message | Cause |
| --- | --- |
| `permission denied` for the key | Step 2 |
| `bind source path does not exist` | The path of the key in `.env` is wrong |
| `set all of them or none` | One of the four values is missing |
| GitHub: "redirect_uri is not associated with this application" | The callback URL differs from `REPOMIND_PUBLIC_URL` |
| "GitHub did not confirm the sign-in" | Often a wrong client secret; see `docker compose logs api` |
| "GitHub does not give you access" | You lost access, or the repository was replaced by one with the same name |

After you replace the private key, everyone must sign in again.
