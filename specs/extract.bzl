"""Extract proprietary build inputs locally, without remote caching."""

def _extract_impl(ctx):
    fields = ctx.actions.declare_directory(ctx.label.name + "/api/fields")
    ctx.actions.run(
        executable = ctx.executable._extractor,
        inputs = [ctx.file.deb],
        outputs = [fields],
        arguments = ["extract", ctx.file.deb.path, fields.path],
        execution_requirements = {"no-remote": "1", "no-cache": "1"},
        mnemonic = "UniFiFields",
    )
    return [DefaultInfo(files = depset([fields]), runfiles = ctx.runfiles(files = [fields]))]

extract_fields = rule(
    implementation = _extract_impl,
    attrs = {
        "deb": attr.label(mandatory = True, allow_single_file = True),
        "_extractor": attr.label(default = Label("//cmd/unifispecs"), executable = True, cfg = "exec"),
    },
)
