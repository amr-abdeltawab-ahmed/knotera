FROM node:24-alpine AS frontend
WORKDIR /src
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend .
RUN npm run build

FROM golang:1.26-alpine AS backend
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend .
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /knotera .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=backend /knotera /knotera
COPY --from=frontend /src/dist /static
ENV STATIC_DIR=/static
EXPOSE 8080
ENTRYPOINT ["/knotera"]
