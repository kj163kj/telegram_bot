FROM node:22.23.4-alpine AS build

WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY index.html vite.config.js ./
COPY public ./public
COPY src ./src
RUN npm run build

FROM node:22.23.4-alpine

RUN npm install --global serve@14.2.4
COPY --from=build /app/dist /app/dist

WORKDIR /app
EXPOSE 80

CMD ["serve", "-s", "dist", "-l", "80"]
