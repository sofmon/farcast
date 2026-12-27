# What a website must do to be published

This page is for you if you write a website, or any application with a web page, and it should one day be open to the internet from a FarCast instance.

> **Built, and never used on a real instance.** The operator opens a website with [`farcast publish`](../../farsight/cli/README.md#farcast-publish--open-an-application-to-the-internet-adr-0026-p3), which was tested only against a pretended cluster ([ADR 0026](../../docs/adr/0026-publishing-an-application.md)). You can write your website by these rules, and `farcast run` it on an instance.

**Only the operator opens a website.** The operator is the person who runs the FarCast instance. They do it with a command, and they are asked first. Your repository cannot ask for it. There is no key for it in the manifest, and there never will be ([why](../README.md#reserved--not-yet-specified)).

A complete example is in [`examples/website`](../examples/website/main.go).

## The short list

1. Listen on port **8080**, at every address.
2. Need no special right.
3. Stop within a few seconds when you get `SIGTERM`.
4. Work with `GET` and `HEAD` alone.
5. Load everything from your own website.
6. Give your application a name of at most 50 characters that does not begin with `farcast-`.
7. Leave the manifest file where it is once your website is open.

## Port 8080, at every address

- FarCast calls every application on port 8080. You cannot choose another port. `EXPOSE` in the Containerfile changes nothing.
- Listen at **every address** (`0.0.0.0` or `[::]`), not only on `127.0.0.1`. In Go, `":8080"` does this.
- Many tools listen only on `127.0.0.1` when you first install them. Such a website cannot be published: FarCast calls it at the address of its container.
- Speak plain HTTP on that port. You need no certificate and no TLS code. **The app's door**, a small part of FarCast that runs beside your application, does that work.

## No special right

- FarCast takes every special right (Linux *capability*) away from your container.
- Ports below 1024 can need such a right. Port 8080 does not.
- Do not run as `root`. Name another user in your Containerfile, for example `USER 65532:65532`. FarCast does not force you to, but your website is safer.

## Stop when you are asked

- An update replaces your container. The old one gets the signal `SIGTERM`.
- Take no new connection then. Finish the answers that are running. End within a few seconds.
- A container that does not end is killed after a while, and it costs money until then.
- Start your server directly, and not through a shell: write `CMD ["website"]`, not `CMD website`. A shell in between may not pass the signal on.

## The name, and the place of the manifest

- The manifest allows a name of 63 characters. **An application with a name of more than 50 can run, but it cannot be published.** FarCast gives its own parts beside your application longer names made from yours, and they need the room.
- **Moving the manifest file to another place in your repository stops the updates of your website.** The operator opens a website for one repository and one manifest file, and a file that was moved counts as another one. FarCast refuses to put your next version online and says why. The version that is online stays online. For the new one, the operator has to close the website, run it and publish it again. The same happens if your repository gets another address. If you must move the file, tell the operator first.

## What works

A published website is of the kind **pages**: public pages that people read.

- Pages, pictures, style sheets, scripts, fonts and files to download, all from your own website.
- Scripts and styles that are written in the page itself, and small pictures and fonts inside it.
- Links to other websites. A visitor may follow them.
- **A search box that uses `GET`**, and addresses such as `?page=2`.
- Your own error pages. They reach the visitor as you send them.
- An answer that goes on for long, such as a large download or a page that sends news as it happens (*server-sent events*). But if your website is full, such an answer can be ended in the middle to let somebody new in. Let the browser connect again by itself. An answer that says nothing for a minute is ended too.
- Redirects. If your server sends a visitor to `http://your-site:8080/docs/`, the app's door makes the address right.

## What does not work

- **A login.** Cookies do not pass, in either direction.
- **A form that uses `POST`.** The visitor gets an error.
- **An upload.**
- **A live connection (WebSocket).**
- **Anything loaded from another website:** scripts, fonts, pictures, video, maps, visitor counters. The visitor's browser refuses to load them. Copy what you need into your own website.
- **A page inside a frame on somebody else's website.**
- **A service worker.**
- **A header of your own in an answer.** Only the headers that a public page needs reach the visitor. These do not: every `X-` header of your own, `Link`, `Refresh`, `WWW-Authenticate`, `Access-Control-Allow-Origin`, and anything new that this page does not name. The ones that do are listed below.

Your website still opens if it uses one of these. The part that needs it stays broken.

One short form with `POST`, such as a contact form, is planned as a kind of its own, **form** (ADR 0026, decision 15). It is not built yet.

## What your application sees of a visitor

It sees very little, and that is the point.

| It arrives | It does not arrive |
|---|---|
| the path and the query (`?page=2`) | cookies |
| the hostname, in `Host` | logins and passwords (`Authorization`) |
| `Accept`, `Accept-Encoding`, `Range` | the name of the browser (`User-Agent`) |
| the headers with which a browser asks whether a page has changed | the page the visitor came from (`Referer`) |
| `Farcast-Public` | the visitor's internet address |

- **`Farcast-Public`** is added to every request from the internet. Your application can use it to tell a stranger from the operator. If one part of your application is not for strangers, look for this header there and refuse.
- **Of your answers, these headers pass:** `Content-Type`, `Content-Length`, `Content-Encoding`, `Content-Language`, `Content-Range`, `Content-Disposition`, `Accept-Ranges`, `ETag`, `Last-Modified`, `Cache-Control`, `Vary`, `Location`, `Retry-After`, `Content-Security-Policy`, `X-Content-Type-Options`, `X-Frame-Options`, `X-Robots-Tag`, `Referrer-Policy`, `Permissions-Policy`, and the three that begin with `Cross-Origin-`. All others end at the app's door, `Set-Cookie` among them. Together your headers may have 16 KiB and 100 lines. Above that the visitor sees FarCast's error page.
- **Give every answer a `Content-Type`.** Without one, the door tells the browser not to guess, and a page is then shown as plain text or offered as a file.
- **A browser keeps your page for one hour at most,** also when your `Cache-Control` says a year. Without `Cache-Control` it asks every time whether the page has changed.
- **For `HEAD`, send the headers and no body.** The usual web servers do that by themselves.
- The path and the query arrive exactly as the visitor's browser wrote them. So a path can still have `%2F` or `..` in it. Do not use it as the name of a file without checking it.
- **Text in the query comes from strangers.** Anyone can write a link to your website with any text in it. Never put that text into a page as it is: escape it first.
- **Do not store something for each visit.** Strangers could fill your storage.
- Please keep no visitor data in your log.

## When it does not answer

- If your application does not answer within 5 seconds, the visitor sees a page from FarCast: *"This site is not available right now."*
- When a new version starts, FarCast waits until port 8080 accepts a connection. Then it sends visitors there. So open the port only when your website is ready.

## Try it yourself

1. Start your container on your own computer, with its port 8080 open to the computer, and as a user that is not `root`.
2. Open it at the network address of your computer, not at `localhost`. If it answers there on port 8080, it listens at every address.
3. Turn cookies off in your browser. Your pages must still work.
4. Look at the network list in your browser's tools. Every line must come from your own website.
5. Stop the container. It must end within a few seconds.
