FROM node:22.15.0-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-audit
COPY . .
ENV REACT_APP_API_URL=/api
ENV REACT_APP_KEYCLOAK_URL=http://localhost:8080
ENV REACT_APP_KEYCLOAK_REALM=reports-realm
ENV REACT_APP_KEYCLOAK_CLIENT_ID=reports-frontend
RUN npm run build
FROM nginx:1.28.0-alpine
COPY --from=build /app/build /usr/share/nginx/html
COPY nginx.conf /etc/nginx/conf.d/default.conf
EXPOSE 3000
CMD ["nginx", "-g", "daemon off;"]
