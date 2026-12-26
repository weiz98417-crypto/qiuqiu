{{flutter_js}}
{{flutter_build_config}}

// Ship the renderer with the app so startup does not depend on a public CDN.
_flutter.loader.load({
  config: {canvasKitBaseUrl: "canvaskit/"}
});
