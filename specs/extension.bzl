"""Expose each pinned release as an independently buildable fields directory."""

load("@bazel_tools//tools/build_defs/repo:http.bzl", "http_file")

def _catalog_impl(ctx):
    rules = ['load("@unifi_gnmi//specs:extract.bzl", "extract_fields")']
    for version in ctx.attr.versions:
        rules.append('extract_fields(name = "{v}", deb = "@unifi_deb_{v}//file", visibility = ["//visibility:public"])'.format(v = version))
    ctx.file("BUILD.bazel", "\n".join(rules) + "\n")

_catalog = repository_rule(implementation = _catalog_impl, attrs = {"versions": attr.string_list()})

def _specs_impl(ctx):
    versions = []
    for release in json.decode(ctx.read(Label("//specs:releases.json"))):
        v = "v" + release["version"].replace(".", "_")
        versions.append(v)
        http_file(name = "unifi_deb_" + v, urls = [release["url"]], sha256 = release["sha256"])
    _catalog(name = "unifi_specs", versions = versions)

unifi_specs = module_extension(implementation = _specs_impl)
