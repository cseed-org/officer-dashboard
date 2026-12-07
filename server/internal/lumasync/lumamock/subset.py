"""Trim Luma's OpenAPI spec to the operations and webhooks the dashboard uses.

Run from this directory:
  curl -sS https://public-api.luma.com/openapi.json -o /tmp/luma-openapi.json
  python3 subset.py /tmp/luma-openapi.json > testdata/openapi.json
"""
import json
import sys

OPS = {
    '/v1/api-keys/get-self': 'get',
    '/v1/entities/lookup': 'get',
    '/v1/events/get': 'get',
    '/v1/events/create': 'post',
    '/v1/events/update': 'post',
    '/v1/events/guests/list': 'get',
    '/v1/events/guests/update-status': 'post',
    '/v1/images/create-upload-url': 'post',
    '/v2/webhooks/create': 'post',
    '/v1/webhooks/list': 'get',
    '/v1/webhooks/delete': 'post',
}
HOOKS = ['event.updated', 'event.canceled', 'guest.registered', 'guest.updated']
DROP = ('example', 'examples', 'description', 'summary', 'tags', 'x-mint', 'deprecated')

spec = json.load(open(sys.argv[1], encoding='utf8'))
schemas = spec['components']['schemas']


def strip(o):
    if isinstance(o, dict):
        return {k: strip(v) for k, v in o.items() if k not in DROP}
    if isinstance(o, list):
        return [strip(v) for v in o]
    return o


def refs(o, found):
    if isinstance(o, dict):
        r = o.get('$ref')
        if r and r.startswith('#/components/schemas/'):
            name = r.rsplit('/', 1)[1]
            if name not in found:
                found.add(name)
                refs(schemas[name], found)
        for v in o.values():
            refs(v, found)
    elif isinstance(o, list):
        for v in o:
            refs(v, found)


out = {'openapi': spec['openapi'], 'info': {'title': spec['info']['title'], 'version': spec['info']['version']},
       'servers': spec['servers'], 'paths': {}, 'webhooks': {}, 'components': {'securitySchemes': spec['components']['securitySchemes'], 'schemas': {}}}
for path, method in OPS.items():
    op = spec['paths'][path][method]
    out['paths'][path] = {method: strip({k: op[k] for k in ('parameters', 'requestBody', 'responses') if k in op})}
for hook in HOOKS:
    out['webhooks'][hook] = strip(spec['webhooks'][hook])
found = set()
refs(out, found)
out['components']['schemas'] = {n: strip(schemas[n]) for n in sorted(found)}
json.dump(out, sys.stdout, indent=1, sort_keys=True)
sys.stdout.write('\n')
