# Ubuntu container server 40 Mo
FROM docker.io/library/ubuntu:26.04

LABEL Author chdeul
LABEL version oct-2026

# Run as non root
RUN groupadd myproxy && useradd -g myproxy -d /app myproxy
USER myproxy

WORKDIR /app
COPY proxy.bin /app/proxy.bin

COPY custom    /app/custom
COPY resources /app/resources
COPY proxy.yml /app/proxy.yml

# Possible volumes
# xxxxx:/app/proxy.yml \
# yyyyy:/app/custom \
# zzzzz:/app/resources \

# Possible ENV variables
# RP_PROXY_USEDURL         client url to access front proxy
# RP_PROXY_RESOURCESPATH   context path to access local ressources
# RP_PROXY_TRACE           TRUE : logging trace, FALSE or not
# RP_PROXY_CERTFILE        server https proxy certificates
# RP_PROXY_AGECOOKIE       session or age in seconds (43200=12h)
# RP_PROXY_USERHEADER      name of http Header of logged username
#
# RP_OIDC_ISSUER    oidc provider configuration
# RP_OIDC_IDENT
# RP_OIDC_SECRET
# RP_OIDC_AUTHMETHOD
# RP_OIDC_UIDFIELD
# RP_OIDC_ROOTCA

# RUN chmod u+x /app/proxy.bin

EXPOSE 443
ENTRYPOINT ["/app/proxy.bin"]
CMD [ ]
