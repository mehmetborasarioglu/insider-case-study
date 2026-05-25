// Initializer for the embedded Swagger UI. Lives in its own file so the
// docs page can be served under a strict CSP without `script-src
// 'unsafe-inline'`.

window.onload = () => {
  window.ui = SwaggerUIBundle({
    url: '/openapi.yaml',
    dom_id: '#swagger-ui',
    deepLinking: true,
    presets: [SwaggerUIBundle.presets.apis, SwaggerUIStandalonePreset],
    layout: 'StandaloneLayout',
    // Default "Try it out" calls to the host serving this page. Works
    // for both localhost and Cloud Run without per deploy config.
    requestInterceptor: (req) => {
      try {
        const u = new URL(req.url);
        if (u.host === 'localhost' || u.host === 'localhost:8080') {
          u.protocol = window.location.protocol;
          u.host = window.location.host;
          req.url = u.toString();
        }
      } catch (e) { /* relative URLs are fine */ }
      return req;
    },
  });
};
