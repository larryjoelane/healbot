const http = require("http");
const fs = require("fs");
const path = require("path");

const port = Number(process.env.PORT) || 8080;
const apiBase = process.env.API_BASE_URL || "http://localhost:5088";
const publicDir = path.join(__dirname, "public");

const types = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
};

const server = http.createServer((req, res) => {
  const url = new URL(req.url || "/", "http://127.0.0.1");
  if (url.pathname === "/config.js") {
    res.writeHead(200, {
      "Content-Type": "application/javascript; charset=utf-8",
      "Cache-Control": "no-store",
    });
    res.end("window.API_BASE_URL = " + JSON.stringify(apiBase) + ";\n");
    return;
  }

  const requested = url.pathname === "/" ? "/index.html" : url.pathname;
  const full = path.normalize(path.join(publicDir, requested));
  if (full !== publicDir && !full.startsWith(publicDir + path.sep)) {
    res.writeHead(400, { "Content-Type": "text/plain; charset=utf-8" });
    res.end("bad path");
    return;
  }

  fs.readFile(full, (err, data) => {
    if (err) {
      res.writeHead(404, { "Content-Type": "text/plain; charset=utf-8" });
      res.end("not found");
      return;
    }
    res.writeHead(200, { "Content-Type": types[path.extname(full)] || "application/octet-stream" });
    res.end(data);
  });
});

server.listen(port, () => {
  process.stdout.write("buggy-ui listening on " + port + " api " + apiBase + "\n");
});
