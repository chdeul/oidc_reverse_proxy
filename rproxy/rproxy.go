package rproxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"main/auth"
	"main/tools"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
)

// Var globales : prétraitement invariant
var proxies []*httputil.ReverseProxy
var ips [][]string
var users [][]string

// Decompose une url string
func mustParse(raw string) *url.URL {
	u, _ := url.Parse(raw)
	return u
}

// Equivalence de hostname  *.xxx.yy  zzz.xxx.yy
func matchDomain(pattern, domain string) bool {

	// Simple (cas sensitive)
	if !strings.HasPrefix(pattern, "*.") {
		return pattern == domain
	}
	// Wildcard
	suffix := pattern[1:] // sans *
	return strings.HasSuffix(domain, suffix) && len(strings.TrimSuffix(domain, suffix)) > 1
}

// Get IP of input request
func getSourceIP(r *http.Request) string {

	// 1. X-Forwarded-For
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	// 2. X-Real-IP
	if xrip := r.Header.Get("X-Real-IP"); xrip != "" {
		return xrip
	}
	// 3. RemoteAddr
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return ip
	}
	return r.RemoteAddr
}

// Ip matching cidr expression
func ipInRange(ipStr, cidr string) bool {

	// remote IP correcte
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	// Exact match  (no cidr range)
	if ipStr == cidr {
		return true
	}
	// Range  /xx
	_, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		// Bad cidr range
		return false
	}
	// Check range
	return ipNet.Contains(ip)
}

// Fait ce qui peut être fait avant, une seule fois
func Init() {

	// Liste des backends proxies
	proxies = make([]*httputil.ReverseProxy, len(tools.Cfg.Backends))

	// Chaque Backend possible : dans l'ordre
	for i, tbe := range tools.Cfg.Backends {

		// Le crée
		ube := mustParse(tbe.Url)
		proxy := &httputil.ReverseProxy{
			Rewrite: func(req *httputil.ProxyRequest) {

				// Changement host,protocol -> Out req
				req.Out.URL.Scheme = ube.Scheme
				req.Out.URL.Host = ube.Host

				// Recombinaison du path
				if tbe.Path != ube.Path {
					suf, _ := strings.CutPrefix(req.Out.URL.Path, tbe.Path)
					req.Out.URL.Path = path.Join(ube.Path, suf)
					req.Out.URL.RawPath = req.Out.URL.EscapedPath()
				}
				// Ajoute les X-forwarded
				req.SetXForwarded()
			},
		}
		// Erreur retransmission and trace
		proxy.ErrorHandler = errorHandler

		// Trace globale des requetes eventuelle
		if tools.Cfg.Proxy.Trace {
			proxy.ModifyResponse = func(resp *http.Response) error {
				r := resp.Request
				q := r.URL.RawQuery
				if len(q) > 32 {
					q = q[:32] + "..."
				}
				fmt.Println(r.Host, " ", r.Method, " ", r.URL.Path, " ", q, " --> ", resp.StatusCode)
				return nil
			}
		}
		// Le mémorse
		proxies[i] = proxy
	}

	// Liste des listes d'ip splitées
	ips = make([][]string, len(tools.Cfg.Locations))

	// Liste des listes d'users splités
	users = make([][]string, len(tools.Cfg.Locations))

	// Pour chaque Location possible : dans l'ordre
	for i, loc := range tools.Cfg.Locations {
		lu := strings.Split(loc.Users, "|")
		var lu2 []string
		for _, u := range lu {
			w := strings.TrimSpace(u)
			if w != "" {
				lu2 = append(lu2, w)
			}
		}
		users[i] = lu2
		li := strings.Split(loc.IpList, "|")
		var li2 []string
		for _, i := range li {
			w := strings.TrimSpace(i)
			if w != "" {
				li2 = append(li2, w)
			}
		}
		ips[i] = li2
	}

	// Point d'entree, toutes sortes d'url et virtual host
	// Fait le job dynamique à chaque requete (chaque goroutine)
	http.HandleFunc("/", serveProxy)
}

// Trouve la bonne route
func serveProxy(w http.ResponseWriter, r *http.Request) {

	// Filtrage sur ip,user,auth, traitements spéciaux
	r, status, ret := filtreLocation(r)

	// Cas normal, passe au backend
	if status == http.StatusOK {

		// Trouve le bon backend
		i := filtreBackend(r.Host, r.URL.Path)
		if i < 0 {
			// Pas trouvé
			w.WriteHeader(http.StatusNotFound)
			return
		}
		proxy := proxies[i]
		if proxy == nil {
			// Pas trouvé
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if ret != nil {

			// Transmet les nouveaux cookies éventels
			if len(ret.Setc) > 0 {
				r.Header.Set("Cookie", ret.Cookie)
			}

			// Transmet les nouveaux headers
			if len(ret.Seth) > 0 {
				for h, v := range ret.Seth {
					r.Header.Set(h, v)
				}
			}
			// Transmet les nouvelles data
			if len(ret.Data) > 0 || r.ContentLength == 0 {
				r.Body = io.NopCloser(bytes.NewReader(ret.Data))
				r.ContentLength = int64(len(ret.Data))
			}
			// Dump request
			if locTrace(r) == "dump" {
				fmt.Println("")
				fmt.Println("\033[31mREWRITTEN\033[0m")
				myDumpRequest(r)
			}
			// Reponse avec nouveaux set cookies éventels en retour
			if len(ret.Setc) > 0 {
				for _, sc := range ret.Setc {
					w.Header().Add("Set-Cookie", sc)
				}
			}
		}
		// **** Transmet la requette au back end et recoit la reponse ****
		proxy.ServeHTTP(w, r)
		return
	}
	// Requiert une auth préalable
	if status == http.StatusNonAuthoritativeInfo {

		// Si SSO configuré
		if tools.Cfg.Openidc.Active {

			// Redirigine en externe vers /frontal/login  -> browser -> ici ClientLogin -> browser -> vers SSO
			//redir := "?redirect=" + r.URL.EscapedPath()
			//http.Redirect(w, r, tools.Cfg.Proxy.UsedUrl + tools.Cfg.Openidc.LoginPath + redir, http.StatusFound)

			// Alternative : Appel direct en interne ClientLogin -> browser -> vers SSO
			q := r.URL.Query()
			q.Add("redirect", r.URL.EscapedPath())
			r.URL.RawQuery = q.Encode()
			r.URL.Path = tools.Cfg.Openidc.LoginPath
			auth.ClientLogin(w, r)

		} else {
			// Non autorisé
			w.WriteHeader(http.StatusForbidden)
		}
		return
	}
	// Intercepté et renvoie un contenu calculé/patché
	if status == http.StatusAlreadyReported {

		// Custom http status code
		if ret.Code > 0 {
			w.WriteHeader(ret.Code)
		} else if len(ret.Data) == 0 {
			w.WriteHeader(http.StatusOK)
		}
		// Custom response data
		if len(ret.Data) > 0 {
			// data non nulles
			data := ret.Data
			// Cas standards seulement ( json ou formdata )
			if data[0] == '{' || data[0] == '[' {
				w.Header().Set("Content-Type", "application/json")
				w.Write(data)
			} else if r.Method == http.MethodPost {
				w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
				w.Write(data)
			} else { // texte, html
				w.Write(data)
			}
		}
		// Custom Set cookie in response    "MyCook=value; Path=/; Max-Age=0; HttpOnly; Secure;"
		for _, sc := range ret.Setc {
			if sc != "" {
				w.Header().Add("Set-Cookie", sc) // TODO Encode cookie value if not  ?
			}
		}
		// Custom other header in response (may override default content-type above)
		for sh, hv := range ret.Seth {
			if sh != "" {
				w.Header().Set(sh, hv)
			}
		}
		return
	}
	// Non conforme aux filtres : status d'erreur
	w.WriteHeader(status)
}

// Trouve vers le bon backend
func filtreBackend(host, upath string) int {

	// Chemin demandé: non vide
	path := upath
	if path == "" {
		path = "/"
	}
	// Backends possibles : dans l'ordre
	for i, tbe := range tools.Cfg.Backends {
		// Si non virtual host ou  host matche
		if tbe.Host == "" || matchDomain(tbe.Host, host) {
			// Si contextroot matche
			if strings.HasPrefix(path, tbe.Path) {
				// Trouvé
				return i
			}
		}
	}
	// Non trouvé
	return -1
}

// Config de trace pour cette Location
type traceKey struct{}

func locTrace(r *http.Request) string {
	trace, ok := r.Context().Value(traceKey{}).(string)
	if !ok {
		return ""
	}
	return trace
}

func filtreLocation(r *http.Request) (*http.Request, int, *ReturnJs) {

	// Ip source (si besoin)
	ip := ""

	// Chemin demandé: non vide
	path := r.URL.Path
	if path == "" {
		path = "/"
	}

	// Location posssibles : dans l'ordre
	for i, loc := range tools.Cfg.Locations {

		// Si Matche
		if strings.HasPrefix(path, loc.Path) {

			if loc.Trace != "" && loc.Trace != "false" {

				// Dump request
				if loc.Trace == "dump" {
					myDumpRequest(r)
				}
				// Trace cette requete
				ctx := context.WithValue(r.Context(), traceKey{}, loc.Trace)
				r = r.WithContext(ctx)
			}

			// Contrainte authentifié
			if loc.Auth {

				// La requete est-elle authentifiée (by JWT token)
				user := getAuthUser(r)

				// Echec ou pas d'authentification
				if user == "" {
					// Efface le header éventuel auth reçu X-Forwarded-User
					r.Header.Del(tools.Cfg.Proxy.UserHeader)

					// Demande une redirection vers sso
					return r, http.StatusNonAuthoritativeInfo, nil
				}
				// Transmet au backend l'utilisateur logué X-Forwarded-User
				r.Header.Set(tools.Cfg.Proxy.UserHeader, user)

				// Contrainte user seulements
				if loc.Users != "" {

					// Liste des users possibles
					lu := users[i]

					// Utilisateur non autorisé ?
					if !slices.Contains(lu, user) {
						return r, http.StatusForbidden, nil
					}
				}
			}
			// Contrainte ip source
			if loc.IpList != "" {

				// Ip source de la requete (si pas déjà)
				if ip == "" {
					ip = getSourceIP(r)
				}
				// Liste des cidr possibles
				li := ips[i]

				// Cherche si matche
				found := false
				for _, cidr := range li {
					if cidr != "" && ipInRange(ip, cidr) {
						found = true
						break
					}
				}
				// Ip Non autorisée ?
				if !found {
					return r, http.StatusForbidden, nil
				}
			}
			// Javascript to execute ( uniquement si pas déjà en cours )
			if loc.ExecJs != "" && r.Header.Get("X-Internal-Call") != "true" {

				// Précharge
				if len(loc.Content) == 0 {
					loc.Content = loadContent(loc.ExecJs)
				}
				// On error : do not retry
				if len(loc.Content) == 0 {
					loc.ExecJs = ""
					return r, http.StatusNotFound, nil
				}
				if loc.Trace != "" && loc.Trace != "false" {
					fmt.Print()
					fmt.Println("\033[31m", loc.ExecJs, " ", r.Host, " ", r.Method, " ", r.URL.Path, "\033[0m ", r.URL.RawQuery)
				}
				// ***** Execute Js file *******
				ret := executeJs(loc.Content, r)

				if loc.Trace != "" && loc.Trace != "false" {
					if ret != nil && ret.Code > 0 {
						fmt.Println("\033[31m => data nb:", len(ret.Data), "cookie",
							strings.Count(ret.Cookie, "=")+1,
							"set-c", len(ret.Setc), "headers",
							len(ret.Seth), " --> ", ret.Code, "\033[0m")
					} else {
						fmt.Println(" =>", r.Host, r.Method, r.URL.Path, r.URL.RawQuery)
						if ret != nil {
							fmt.Println("\033[31m => data nb:", len(ret.Data), "cookie",
								strings.Count(ret.Cookie, "=")+1,
								"set-c", len(ret.Setc), "headers",
								len(ret.Seth), "\033[0m")
						}
					}
				}
				if ret != nil && ret.Code > 0 {
					// Return custom reponse
					return r, http.StatusAlreadyReported, ret
				}
				// Appel normal r, otionnellement patchée par js
				return r, http.StatusOK, ret

				// Place holder file to return
			} else if loc.PhFile != "" {

				// Précharge
				if len(loc.Content) == 0 {
					loc.Content = loadContent(loc.PhFile)
				}
				// On error : do not retry
				if len(loc.Content) == 0 {
					loc.PhFile = ""
					return r, http.StatusNotFound, nil
				}
				// Ne transmet pas au backend, retourne content
				ret := ReturnJs{Code: http.StatusOK, Data: loc.Content}
				return r, http.StatusAlreadyReported, &ret

				// Placeholder direct content to return
			} else if len(loc.Content) > 0 {

				// Ne transmet pas au backend, retourne content
				ret := ReturnJs{Code: http.StatusOK, Data: loc.Content}
				return r, http.StatusAlreadyReported, &ret
			}
		}
	}
	// Contraintes passées
	return r, http.StatusOK, nil
}

// Charge un fichier
func loadContent(filename string) []byte {
	data, err := os.ReadFile(filename)
	if err != nil {
		fmt.Println("Fichier non trouvé ! :v" + filename)
		return nil
	}
	return data
}

// Regarde si l'appelant s'était déjà authentifié
func getAuthUser(r *http.Request) string {

	// Extract cookie JWT
	token := auth.ExtractJwt(r)
	if token == "" {
		return "" // No one
	}
	// Extract user
	user, _, _ := auth.ParseToken(token)

	// Logged user ( or "" if expired or invalid )
	return user
}

// En cas d'erreur
func errorHandler(w http.ResponseWriter, r *http.Request, err error) {
	http.Error(w, err.Error(), http.StatusBadGateway)
}

func myDumpRequest(r *http.Request) {
	fmt.Printf("Méthode : %s\n", r.Method)
	fmt.Printf("URL     : %s\n", r.URL.String())
	fmt.Printf("URI     : %s\n", r.RequestURI)
	fmt.Printf("Proto   : %s\n", r.Proto)
	fmt.Printf("Host    : %s\n", r.Host)
	fmt.Printf("Remote  : %s\n", r.RemoteAddr)
	fmt.Printf("NbBytes : %d\n", r.ContentLength)
	fmt.Printf("Headers :\n")
	r.Header.Write(os.Stdout)
	fmt.Printf("\n")
}

func myDumpResponse(r *http.Response) {
	fmt.Printf("=> Status : %d\n", r.StatusCode)
	fmt.Printf("NbBytes   : %d\n", r.ContentLength)
	fmt.Printf("Headers   :\n")
	r.Header.Write(os.Stdout)
	fmt.Printf("\n")
}
