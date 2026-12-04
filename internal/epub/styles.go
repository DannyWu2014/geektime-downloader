package epub

const mainCSS = `/* EPUB stylesheet tuned for WeRead (day/night/sepia theme friendly) */
body {
  line-height: 1.75;
  margin: 0;
  padding: 0 0.5em;
  word-wrap: break-word;
}

.cover-page {
  text-align: center;
  margin: 0;
  padding: 0;
}

.cover-page img {
  max-width: 100%;
  max-height: 100%;
  margin: 0 auto;
  display: block;
}

.title-page {
  text-align: center;
  margin-top: 20%;
  padding: 0 1em;
}

.book-title {
  font-size: 1.8em;
  font-weight: bold;
  line-height: 1.35;
  margin: 0 0 0.6em 0;
}

.book-subtitle {
  font-size: 1.1em;
  opacity: 0.85;
  margin: 0 0 1.2em 0;
}

.book-author {
  font-size: 1em;
  margin: 0 0 0.8em 0;
}

.book-intro {
  font-size: 0.9em;
  opacity: 0.8;
  text-align: left;
  margin-top: 1.5em;
  line-height: 1.6;
}

.part-page {
  text-align: center;
  margin-top: 30%;
  padding: 0 1em;
}

.part-title {
  font-size: 1.6em;
  font-weight: bold;
  line-height: 1.4;
  padding-bottom: 0.5em;
  border-bottom: 1px solid rgba(128, 128, 128, 0.35);
}

h1.article-title {
  font-size: 1.45em;
  font-weight: bold;
  line-height: 1.4;
  margin: 0.4em 0 1em 0;
  padding-bottom: 0.45em;
  border-bottom: 1px solid rgba(128, 128, 128, 0.3);
}

h2 {
  font-size: 1.2em;
  font-weight: bold;
  line-height: 1.4;
  margin: 1.4em 0 0.6em 0;
  padding-left: 0.5em;
  border-left: 3px solid rgba(128, 128, 128, 0.6);
}

h3 {
  font-size: 1.08em;
  font-weight: bold;
  line-height: 1.4;
  margin: 1.1em 0 0.5em 0;
}

h4, h5, h6 {
  font-size: 1em;
  font-weight: bold;
  line-height: 1.4;
  margin: 0.9em 0 0.4em 0;
}

p {
  margin: 0.7em 0;
}

a {
  text-decoration: underline;
  word-break: break-all;
}

img {
  max-width: 100%;
  height: auto;
  display: block;
  margin: 0.8em auto;
}

blockquote {
  margin: 0.8em 0;
  padding: 0.5em 0.9em;
  border-left: 3px solid rgba(128, 128, 128, 0.45);
  background-color: rgba(128, 128, 128, 0.06);
}

blockquote p {
  margin: 0.4em 0;
}

pre {
  margin: 0.9em 0;
  padding: 0.75em;
  border-radius: 4px;
  background-color: rgba(128, 128, 128, 0.1);
  font-family: monospace;
  font-size: 0.85em;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-word;
  overflow-x: auto;
}

code {
  font-family: monospace;
  font-size: 0.9em;
  padding: 0.1em 0.3em;
  border-radius: 3px;
  background-color: rgba(128, 128, 128, 0.12);
}

pre code {
  padding: 0;
  background-color: transparent;
  font-size: 1em;
}

ul, ol {
  margin: 0.6em 0;
  padding-left: 1.6em;
}

li {
  margin: 0.3em 0;
}

table {
  border-collapse: collapse;
  width: 100%;
  margin: 1em 0;
  font-size: 0.9em;
}

th, td {
  border: 1px solid rgba(128, 128, 128, 0.35);
  padding: 0.4em 0.6em;
  text-align: left;
  vertical-align: top;
}

th {
  font-weight: bold;
  background-color: rgba(128, 128, 128, 0.1);
}

hr {
  border: none;
  border-top: 1px solid rgba(128, 128, 128, 0.3);
  margin: 1.2em 0;
}

.media-placeholder {
  font-size: 0.9em;
  opacity: 0.75;
  padding: 0.5em 0.8em;
  border: 1px dashed rgba(128, 128, 128, 0.4);
  border-radius: 4px;
  text-align: center;
}
`
