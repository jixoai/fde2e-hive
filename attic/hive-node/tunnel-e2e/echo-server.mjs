// E2E 回显服务：证明 site.worker → frps → frpc → 本地服务 全链路到达。
import { createServer } from "node:http";

const port = Number(process.env.PORT ?? 8080);

createServer((req, res) => {
  const chunks = [];
  req.on("data", (chunk) => chunks.push(chunk));
  req.on("end", () => {
    res.writeHead(200, { "content-type": "application/json; charset=utf-8" });
    res.end(
      JSON.stringify({
        ok: true,
        service: "tunnel-e2e-echo",
        method: req.method,
        url: req.url,
        host: req.headers.host,
        body: Buffer.concat(chunks).toString("utf8"),
      }),
    );
  });
}).listen(port, "0.0.0.0", () => {
  console.log(`[tunnel-e2e-echo] listening on ${port}`);
});
