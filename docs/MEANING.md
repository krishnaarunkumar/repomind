# Search by meaning

RepoMind finds code by its words and relationships, without any service outside your server. **Search by meaning** adds code
that says the same with other words. It needs a key of [Voyage AI](https://www.voyageai.com) and is off until you turn it on.

> **Not tried with the real service yet.** The connection was built from Voyage's documentation and tested with a stand-in.
> How much it improves the results is not known.

## What is sent

| When | What |
| --- | --- |
| After an index run | For each function and type: its path, name, comment and code, at most 6,000 characters. Only what is new or changed |
| When you make a context pack | The text of the task |

Nothing is sent for a repository whose owner has not turned it on. Turning it off deletes the stored vectors. What was sent before
stays with Voyage AI.

**Voyage AI may keep what it gets and use it for training**, unless you opt out. According to its
[FAQ](https://docs.voyageai.com/docs/faq) (read in December 2026), an administrator of the Voyage organization can opt out in the
dashboard, which needs a payment method. Do this before you send private code.

## What it costs

In December 2026, `voyage-code-4` cost $0.12 for a million tokens after 200 million free ones
([prices](https://docs.voyageai.com/docs/pricing)). RepoMind itself (162 files) has roughly 0.4 million tokens by our estimate.

RepoMind adds up the tokens that Voyage reports and stops at a limit for each calendar month, 10 million unless you change it. The
limit holds for the whole server.

## Set up

1. Create a key in the Voyage dashboard. Decide about the opt-out first.
2. Add it to `.env`. Never commit this file.

   ```
   REPOMIND_VOYAGE_API_KEY=...
   ```

3. Run `docker compose up -d`.
4. On the card of a repository, switch on **Search by meaning**. Try it with public code first.

When the service fails or the limit is reached, RepoMind goes on with words and relationships and says so in the answer.
