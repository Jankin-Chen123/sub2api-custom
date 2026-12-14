# 模型接口流式反向代理

两份 include 文件适用于已经反向代理本机 8080 的主应用站点。部署时先备份当前站点配置，只修改这四个接口及其内部错误处理。

- model-inference.locations.conf 放在现有主应用 location 内，继承原来的请求头、HTTP 版本、升级设置、请求体限制和超时。
- model-inference.errors.conf 放在同一个 server 内。命名 location 不能放在另一个 location 内。
- 已有的同路径精确 location 应替换，避免重复声明。不要保留旧的 /v1/responses 精确 location 后再包含新文件。

示意配置如下，路径根据实际部署位置填写。

```nginx
server {
    # 保留原有监听、TLS、日志与其他业务配置
    include /path/to/model-inference.errors.conf;
    location ^~ / {
        # 保留现有全部头、超时、HTTP 版本和 200m 等配置
        include /path/to/model-inference.locations.conf;
        proxy_pass http://127.0.0.1:8080;
    }
}
```

仅模型接口关闭请求缓冲、响应缓冲和代理缓存。应用已生成的错误由 proxy_intercept_errors off 原样转交，Nginx 自身产生的 413、502、504 使用相应协议的中文 JSON。请求编号使用 Nginx 生成的 request_id，不回显用户传入的任意编号。进入 HTTP 处理前的连接或 TLS 握手错误，以及 Cloudflare 自身错误，不由这些错误处理 location 控制。

关闭请求缓冲允许应用提前拒绝无效密钥。应用仍需读完并解析合法 JSON 后才能选取模型和账号。慢速上传会较早占用应用连接，继续保留原有读请求体的超时和大小限制。

变更后先执行 nginx -t，通过后平滑重载。验证缺失和无效密钥、超过请求体限制、模拟应用不可达、正常流式返回和现有登录/静态路径。不得使用真实密钥或付费模型调用代替本地协议测试。若回滚，恢复备份并通过 nginx -t 后平滑重载。

本地集成测试使用 NGINX_BINARY 指定可执行程序，再运行 python deploy/tests/test_model_inference_nginx.py。测试仅启动本机临时端口、模拟后端和独立 Nginx 进程。

参见 [Nginx proxy_request_buffering](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_request_buffering) 和 [proxy_intercept_errors](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_intercept_errors)。
