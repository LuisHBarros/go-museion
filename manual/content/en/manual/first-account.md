# First account and setup token

A new library has no accounts. In a minute you have the first one, the account that owns the place.

## Open the front page

Go to your library's address, or `http://localhost:8000` on the machine that runs it. Press *Set up this library*. A form opens under the same words.

![The form for the first account, with fields for the setup token, username, email and password](../../../shots/setup.light.jpg "The first account asks for one thing more: the setup token.")

## Fill it in

1. **Setup token.** The one the server printed in its log. [Install with Docker](install.md) shows how to find it.
2. **Username.** 4 to 64 characters: `a` to `z`, digits, `_`, `.` and `-`. No spaces, no accents. Capitals become small letters.
3. **Email.** Each address can have one account.
4. **Password.** At least six characters, with a letter, a digit and a symbol. *Show* lets you check what you typed.

Press *Create first account*. You are signed in and you see *Your shelves are empty*, with a button to *Add books*. That is the right answer.

If the form complains, read the red line. It names one problem at a time.

Your session stays in a cookie that the browser only keeps over HTTPS, or on the server machine itself. So from another device on a plain `http://` address you cannot sign in. See [HTTPS](https.md).

## What the owner is

This first account is the *Owner*. An owner adds, edits and deletes books, makes accounts for other people and changes the server's settings. Everyone else is a *Reader*, who reads. See [People](people.md).

The token is there because the first account gets all of this. Without it, whoever found your new server first could take it.

There is one thing to take care of: **there is no "forgot my password" link**, and no command that resets one. Another owner can set a new password for you. If you are the only owner, keep the password somewhere safe.

## A lost token

You lose nothing. As long as no account exists, restart the server and read the log again:

```sh
docker compose restart
docker compose logs server | grep setup_token
```

Every start prints a new token, so take the last one. The old ones no longer work.

If you would rather choose the token yourself, set `SETUP_TOKEN`, at least 16 characters, before the server starts. See [First account](../../../../docs/reference/auth.md#first-account).

Once the first account exists, the token does nothing. New people cannot sign up on their own unless you open registration.

Next: [add your first books](first-books.md).
