# How to use reverse proxy "jsexec" field

The __jsexec__ field in config file can be used to do specific treatment or task, on some input request, by calling javascript into proxy server (not on browser).

Examples : 
* Doing a specific and complex filtering ( not only simple ip or user )
* Automate authentication , with csrf requestid and cookies management
* Transform method : a GET logout request  to  POST logout request
* Add some headers before calling backend 
* Etc.

This offer a lot of facilities, and customisations, with no rebuild of proxy binary, no experience of GO proxy source code.

> Warning: the call of javascript may slow a little the request/response : do jsexec treatment only on few  specific requests, even if the cost of calling js is low compare to http call cost.

# Principle

This is an example of calling sequence in case of login automation, needing info ( csrf request-id )

```mermaid
sequenceDiagram
    participant Client
    participant Reverse-Proxy
    participant Javascript
    participant Backend

    Client->>Reverse-Proxy: GET /frontend/tool/login
    Reverse-Proxy-->>Javascript: jsexec call
    Javascript-->>Backend :  httpCall to get info
    Backend-->>Javascript : data with info   
    Javascript--)Javascript : extract info
    Javascript-->>Reverse-Proxy : reWrite request 
    Reverse-Proxy-->>Backend : POST /frontend/tool/login with info
    Backend-->>Reverse-Proxy : automated session , cookie  
    Reverse-Proxy-->>Client : response, logged
    Note over Javascript: No nesting
```

# Features

The clasic format of jsexec file is :

```
function execjs() {

    return { }
}

execjs()
```

This example do nothing : the input request will be transmitted to backend as in normal case.

## Input variables

These javacript string variables are available at start of javasript jsexec file. They contain the request main parameters and headers.

- Remote_User
- Remote_IP
- Method
- Frontend_URL
- Backend_URL
- Query_String
- Authorization
- Cookie
- Content_Type    
- Body           Only if content type of data is json or form-data

## Added functions

Into javascript, you can call standard js functions, offer by goja js runtime. But you have not acces to http fetch, etc.

To do request from jsexec, we have added these functions :

- httpCall   do a http request
- ldapCall   do a ldap search call
- println    do a log  ( if config trace = true )

#### httpCall

```
data = httpCall( method, url, token, body, headers )
```

> __Cookies management__ : Cookies are transmitted to each http request automatically. __Cookie__ variable may be updated after httpCall. Note that __Set_Cookies__ variable contains the all changes of cookie from start of jsexec file. The set cookie wil be return back to browser at end of jsexec file.  You have nothing to do.   To create your own cookie : see Outputs.

- method, url (required) : string,  with query string if needed 
- token, body (optional) : string
- headers (optional) : map[string] of string , example : { "Content-Type": "application/xml", "REMOTE_USER": "Me" }

> Note : for url, you can use a frontend url, or backend url. In case of frontend url associated with jsexec file, called by httpCall, the javascript will be ignored : a normal proxified http call if done (No javacript nesting).

> Note: redirections are followed on httpCall.  TODO: option no_redirection

> Note : __Status__ variable get the return http status code of last httpCall

#### ldapCall

```
data = ldapCall( url, bind, pasword, dn, search_pattern, attr )
```

Search into ldap,  url is required ( ldap://host:port ,  no ldaps)
- For unauthentified : empty bind and password parameters
- To check a password (bind only) : no dn, search_pattern, attr parameters 
- Scope is children of dn    TODO Scope option 

> Note: data format is multi-lines (\n separator)<br>
  attr=valeur,attr=valeur,attr=valeur1:valeur2<br>
  attr=valeur,attr=valeur,attr=valeur1:valeur2:valeur3<br>
  attr=valeur,attr=valeur,attr=valeur1

#### println

Require : into proxy.xml,  Proxy.Trace: true

```
println( string, or var... )
```
> Comments println for production, even if trace is false.

## Outputs returned

you can __return__ in execjs function, either directly the response of initial request (no call of backend), either change-patch-rewrite the initial request to backend (followed by a http call to backend).

#### Direct return

* __int__    : a simple http return code

* __string__ : a simple body of data  (http code will be 200:Ok, and content type will be *json*, except if string starts with  "*form-data&*".

* __object__ : map[field] of string,  fields are :
   - Code   (required)
   - Data  : string
   - Set_Cookies : string  (multiple separated by ", ")
   - any Header :   exemple "Content-Type": "text/html"

> Note: Content-Length is set automaticaly, Set-Cookie from httpCalls too.

#### Request Rewriting

* __object__ : map[field] of string,  fields are :

   - Method
   - Host
   - Url
   - Body
   - any Header

> Note: if no field returned ( empty object {} ),  the normal request will be done to backend.


