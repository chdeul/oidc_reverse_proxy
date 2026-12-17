package rproxy

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"main/auth"
	"main/tools"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/go-ldap/ldap/v3"
)

// Execjs returned structure
type ReturnJs struct {
	Data   []byte            // Body
	Code   int               // http status code
	Setc   []string          // Set-Cookie values
	Cookie string            // Cookies
	Seth   map[string]string // Headers
}

// Global trusted cert
var initOnce sync.Once
var tlsConfig *tls.Config

// Execute javascript with an integrated js-runtime
func executeJs(javascript []byte, r *http.Request) (ret *ReturnJs) {

	// Tracer les erreurs fatales
	defer func() {
		if r := recover(); r != nil {
			fmt.Println("Panic execjs récupérée :", r)
			ret.Code = http.StatusInternalServerError
			ret.Data = nil
			ret.Setc = nil
		}
	}()

	// Js runtime embed in golang
	vm := goja.New()

	// Set a Go value into JS: remote user authenticated if any
	vm.Set("Remote_User", getAuthUser(r))

	// Calcule l'url frontend et backend, sans query
	beUrl := ""
	path := r.URL.Path
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	feUrl := fmt.Sprintf("%s://%s%s", scheme, r.Host, path)

	i := filtreBackend(r.Host, path)
	if i >= 0 {
		if path == "" {
			path = "/"
		}
		be := tools.Cfg.Backends[i]
		path = strings.TrimPrefix(path, be.Path)
		beUrl = be.Url + path
	}
	vm.Set("Frontend_URL", feUrl)
	vm.Set("Backend_URL", beUrl)
	vm.Set("Query_String", r.URL.RawQuery)

	// Autres données potentiellement interessantes
	vm.Set("Authorization", r.Header.Get("Authorization"))
	vm.Set("Cookie", r.Header.Get("Cookie"))
	vm.Set("Set_Cookies", "")
	vm.Set("Remote_IP", getSourceIP(r))
	vm.Set("Method", r.Method)
	vm.Set("Content_Type", r.Header.Get("Content-Type"))

	// Content-Type
	ct := r.Header.Get("Content-Type")
	isJson := strings.Contains(r.Header.Get("Content-Type"), "application/json")
	isFdata := strings.Contains(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
	vm.Set("Content_Type", ct)
	nb := r.ContentLength

	// Json ou form-data body
	if r.Body != nil && nb > 0 && (isJson || isFdata) {

		// Read body and reinject to be able to reread !
		body, err := io.ReadAll(r.Body)
		if err == nil {
			r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
		}
		vm.Set("Body", string(body))
	} else {
		vm.Set("Body", "")
	}

	// Functions usable into js
	registerTools(vm, r)

	// ******************************************************
	// **** Execute JS using that variables, result map  ****
	result, err := vm.RunString(string(javascript))

	if err != nil {
		fmt.Println("Erreur d'exécution js : ", err)
		return &ReturnJs{Code: http.StatusInternalServerError}
	}

	// Resultat du js : map de patchs requete ou données
	ty := result.ExportType().String()

	if strings.HasPrefix(ty, "map") {
		var values map[string]string
		err = vm.ExportTo(result, &values)
		if err != nil {
			fmt.Println("Erreur de retour js : ", err)
			return &ReturnJs{Code: http.StatusInternalServerError}
		}
		// Data ou Patchs de la requete ou resulat
		ret = rewriteRequest(r, values)

	} else if ty == "string" {
		ret = &ReturnJs{Code: 200, Data: []byte(result.String())}

	} else if strings.HasPrefix(ty, "int") {
		ret = &ReturnJs{Code: int(result.ToInteger())}
	} else {

		ret = &ReturnJs{Code: http.StatusInternalServerError}
	}

	// Add set cookies survenus
	ret.Setc = mergeCookies(vm, ret.Setc)
	ret.Cookie = vm.Get("Cookie").String()
	return ret
}

// Selon resultat js : Modifie la requete initiale éventuellement
func rewriteRequest(r *http.Request, values map[string]string) *ReturnJs {

	data := ""
	code := 0
	setc := []string{}
	seth := map[string]string{}
	for param, val := range values {

		// Patchs possibles de requete
		switch param {

		case "Method":
			r.Method = val
		case "Host":
			r.Host = val
		case "Url":
			r.URL, _ = url.Parse(val)
		case "Body":
			r.Body = io.NopCloser(strings.NewReader(val))
			r.ContentLength = int64(len(val))

		// Retour direct des données éventuelle
		case "Code":
			code, _ = strconv.Atoi(val)
		case "Data":
			data = val
		case "Set-Cookies":
			setc = strings.Split(val, ", ")

		// Header divers, Content-Type, ...
		default:
			seth[param] = val
			r.Header.Set(param, val)
		}
	}
	return &ReturnJs{Code: code, Data: []byte(data), Setc: setc, Seth: seth}
}

func registerTools(vm *goja.Runtime, r *http.Request) {

	trace := locTrace(r)

	// Set function to allow fmt log from js
	vm.Set("println", func(args ...interface{}) {
		if trace != "" && trace != "false" {
			fmt.Println(args...)
		}
	})

	// Function to do in js synchronized Http or Ldap Call
	vm.Set("httpCall",

		// Http func callable from js
		func(method, url, token, body string, headers map[string]string) string {

			var ct string
			var buf bytes.Buffer

			// Type de content
			if body != "" {
				// json body
				ct = "application/json"
				if strings.HasPrefix(body, "form-data&") {
					ct = "application/x-www-form-urlencoded"
					body = body[10:]
				}
				buf.ReadFrom(strings.NewReader(body))
			} else {
				// No body
				ct = "text/html; charset=UTF-8"
			}

			// Requete
			req, err := http.NewRequest(method, url, &buf)
			if err != nil {
				return "Request from js error : " + err.Error()
			}

			// X-Forwarded
			req.Header.Set("X-Forwarded-Host", r.Host)
			if r.TLS == nil {
				req.Header.Set("X-Forwarded-Proto", "http")
			} else {
				req.Header.Set("X-Forwarded-Proto", "https")
			}
			clientIP, _, e := net.SplitHostPort(r.RemoteAddr)
			if e != nil {
				req.Header.Set("X-Forwarded-For", clientIP)
			}

			req.Header.Set("User-Agent", r.Header.Get("User-Agent"))
			req.Header.Set("Origin", r.Header.Get("Origin"))
			//req.Header.Set("Referer", r.Header.Get("Referer"))

			//req.Header.Set("Sec-Fetch-*, "")
			//  Sec-fetch-dest:document
			//  Sec-fetch-mode:navigate
			//  Sec-fetch-site:same-origin
			//  Sec-fetch-user:1

			req.Header.Set("Content-Type", ct)
			req.Header.Set("X-Internal-Call", "true")

			cookie := vm.Get("Cookie").String()
			req.Header.Set("Cookie", cookie)
			if token != "" {
				req.Header.Set("Authorization", token)
			}
			// Custom headers (can override computed ct)
			for h, v := range headers {
				req.Header.Set(h, v)
			}
			// Trusted cert
			initOnce.Do(func() {
				tlsConfig = auth.ConfigTrustedCertFiles()
			})
			// Appel depuis js
			client := &http.Client{
				Transport: &http.Transport{
					TLSClientConfig: tlsConfig,
				},
				CheckRedirect: func(req *http.Request, via []*http.Request) error {
					// Evite le rebouclage sur redirection dans execjs
					req.Header.Set("X-Internal-Call", "true")
					return nil // Mais Traite la redirection
				}}

			// Dump request
			if trace == "dump" {
				fmt.Println("")
				fmt.Println("\033[31mINTERNAL\033[0m")
				myDumpRequest(req)
			}
			resp, err := client.Do(req)
			if err != nil {
				fmt.Println("REST request error :", err)
				vm.Set("Resp_Status", http.StatusInternalServerError)
				return ""
			}
			// Dump response
			if trace == "dump" {
				fmt.Println("\033[31mRESPONSE\033[0m")
				myDumpResponse(resp)
			}
			defer resp.Body.Close()

			// Recup des données ( json, xml, text ...)
			data, _ := io.ReadAll(resp.Body)

			// Passer en retour au js
			mergeCookies(vm, resp.Header.Values("Set-Cookie"))
			vm.Set("Status", resp.StatusCode)

			// Renvoie les données au js
			return string(data)
		})

	vm.Set("ldapCall",

		// Ldap search func callable from js
		func(url, bind, pwd, dn, search, attr string) string {

			// Connection open
			l, err := ldap.DialURL(url)
			if l == nil || err != nil {
				return ""
			}
			defer l.Close()

			// Authentified read for get or check password
			if pwd != "" {
				err = l.Bind(bind, pwd)
			} else {
				err = l.UnauthenticatedBind("")
			}
			// Case check password only
			if dn == "" || search == "" || attr == "" {
				if err == nil {
					vm.Set("Status", http.StatusOK)
					return "ok"
				} else {
					vm.Set("Status", http.StatusForbidden)
					return "fail"
				}
			}
			if err != nil {
				fmt.Println("LDAP request error :", err)
				vm.Set("Status", http.StatusInternalServerError)
				return ""
			}
			// TODO not children only
			// Filter on objets "ou=users,dc=ldap,dc=example,dc=org"
			searchRequest := ldap.NewSearchRequest(dn,
				ldap.ScopeChildren, ldap.NeverDerefAliases, 0, 0, false,
				search, strings.Split(attr, ","), nil)

			// Search for the matching attr
			sr, err := l.Search(searchRequest)
			if err != nil {
				fmt.Println("LDAP request error :", err)
				vm.Set("Status", http.StatusInternalServerError)
				return ""
			}
			// Retourne les valeurs des attributs
			// Dans le cas le plus simple : password=xyz
			var result strings.Builder
			for i, entry := range sr.Entries {
				if i != 0 {
					result.WriteString("\n")
				}
				for j, attr := range entry.Attributes {
					if j != 0 {
						result.WriteString(",")
					}
					result.WriteString(attr.Name)
					result.WriteString("=")
					for k, val := range attr.Values {
						if k != 0 {
							result.WriteString(":")
						}
						result.WriteString(val)
					}
				}
			}
			if result.Len() > 0 {
				vm.Set("Status", http.StatusOK)
			} else {
				vm.Set("Status", http.StatusNoContent)
			}
			return result.String()
		})
}

func mergeCookies(vm *goja.Runtime, newset []string) []string {

	// 0. Precedents sets cookies
	oldset := []string{}
	liste := vm.Get("Set_Cookies").String()
	if liste != "" {
		oldset = strings.Split(liste, ", ")
	}
	// Précedents cookies
	cookies := []string{}
	liste = vm.Get("Cookie").String()
	if liste != "" {
		cookies = strings.Split(liste, "; ")
	}
	// 1. Parser la chaîne Cookie existante -> map[nom] -> valeur
	mcook := make(map[string]string)
	for _, cook := range cookies {
		if k, _, ok := strings.Cut(cook, "="); ok {
			mcook[k] = cook
		}
	}
	now := time.Now()

	// 2. Appliquer chaque Set-Cookie : k=v; .....
	for _, sc := range newset {
		c, err := http.ParseSetCookie(sc)
		if err != nil {
			fmt.Printf("error parse set-cookie %s\n", sc)
			continue
		}
		// Cookie supprimé ?
		deleted := c.MaxAge < 0 || (!c.Expires.IsZero() && c.Expires.Before(now))
		if deleted {
			delete(mcook, c.Name)
		} else {
			// Remplace ou ajoute
			mcook[c.Name] = c.Name + "=" + c.Value
		}
		// Set Cookie remplacé ou ajouté
		for i, os := range oldset {
			// Deja ?
			if strings.HasPrefix(os, c.Name+"=") {
				// Supprime
				oldset = append(oldset[:i], oldset[i+1:]...)
			}
		}
		// Ajoute le set cookie
		oldset = append(oldset, sc)
	}

	// 3. Reconstruire la chaîne Cookie
	vm.Set("Cookie", strings.Join(slices.Collect(maps.Values(mcook)), "; "))

	// 4 Fusionner les set cookies
	vm.Set("Set_Cookies", strings.Join(oldset, ", "))
	return oldset
}
