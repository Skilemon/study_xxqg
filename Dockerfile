FROM ubuntu:noble

ARG DEBIAN_FRONTEND=noninteractive
ARG TARGETARCH
ARG TZ="Asia/Shanghai"

RUN  apt-get -qq update && \
     apt-get -qq install -y --no-install-recommends tzdata ca-certificates libglib2.0-0t64 libnss3 libnspr4 libatk1.0-0t64 libatk-bridge2.0-0t64 libcups2t64 libdrm2 \
         libdbus-1-3 libexpat1 libxcb1 libxkbcommon0 libx11-6 libxcomposite1 libxdamage1 libxext6 libxfixes3 libxrandr2 libgbm1 libpango-1.0-0 \
         libcairo2 libasound2t64 libatspi2.0-0t64 && \
     ln -sf /usr/share/zoneinfo/${TZ} /etc/localtime && \
     echo ${TZ} > /etc/timezone && \
     dpkg-reconfigure --frontend noninteractive tzdata &&\
     rm -rf /var/lib/apt/lists/* && \
     mkdir /opt/config/

COPY conf/config_default.yml /opt/config/config.yml
COPY conf/QuestionBank.db /opt/QuestionBank.db

# --chmod 在 COPY 阶段就写好权限。若改用 RUN chmod，overlay 需要把文件 copy-up
# 到新层才能记录新的权限位，会额外产生一个与二进制等大的层。
COPY --chmod=777 ./dist/docker_linux_$TARGETARCH*/study_xxqg /opt/study_xxqg

# --init 会下载 chromium 并真实启动一次浏览器。locales 只决定浏览器 UI 的语言，
# 与网页渲染无关，因此紧接着裁到只剩中英文；必须与 --init 同层执行，否则删除动作
# 自身会形成新层，被删掉的文件仍然留在上一层，体积不会减少。
# 末尾的 test 是构建期断言：浏览器未成功下载时 find 会因路径不存在而失败，
# 从而让构建立即报错，而不是产出一个缺少浏览器的镜像。
RUN  cd /opt/ && ./study_xxqg --init && \
     find /opt/tools/browser -type f -path "*/locales/*.pak" \
          ! -name "en-US.pak" ! -name "zh-CN.pak" -delete && \
     test "$(find /opt/tools/browser -type f -path '*/locales/*.pak' | wc -l)" -ge 2

EXPOSE 8080

VOLUME /opt/config

CMD cd /opt && ./study_xxqg