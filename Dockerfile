FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod *.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /link2video-bot .

FROM denoland/deno:bin-2.9.7 AS deno
FROM python:3.12-slim-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg \
    && rm -rf /var/lib/apt/lists/* \
    && pip install --no-cache-dir 'yt-dlp[default]>=2025.11.12' \
    && useradd --create-home --uid 10001 bot
COPY --from=deno /deno /usr/local/bin/deno
COPY --from=build /link2video-bot /usr/local/bin/link2video-bot
USER bot
ENTRYPOINT ["link2video-bot"]
