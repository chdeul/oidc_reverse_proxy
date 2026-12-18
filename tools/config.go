package tools

import (
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Structure de données de config
type Config struct {
	Proxy struct {
		Protocol      string
		ListenIp      string
		Port          string
		CertFile      string
		KeyFile       string
		UsedUrl       string
		TokenSecret   string
		AgeCookie     string
		UserHeader    string
		ResourcesPath string
		RootCA        string
		Trace         bool
	}
	Openidc struct {
		Active      bool
		Issuer      string
		Ident       string
		Secret      string
		LoginPath   string
		Callback    string
		PostLogout  string
		FrontLogout string
		Scope       []string
		AuthMethod  string
		UidField    string
	}
	Backends []struct {
		Host string
		Path string
		Url  string
	}
	Locations []struct {
		Path    string
		Auth    bool
		Users   string
		IpList  string
		Content []byte
		ExecJs  string
		PhFile  string
		Trace   string
	}
}

// Config globale chargée
var Cfg Config

func LoadProxyConfig(dir string) error {

	// Lecture fichier
	err := LoadAnyConfig(dir+"/proxy.yml", &Cfg)
	if err != nil {
		fmt.Println("Fichier config erroné : ", err)
		return err
	}
	// Preference to env variables
	loadEnvVars(&Cfg)

	return err
}

// Charge une configuration yaml
func LoadAnyConfig(filepath string, ptr any) error {

	data, err := os.ReadFile(filepath)
	if err != nil {
		fmt.Println("Fichier config non trouvé", filepath)
		return err
	}
	if err := yaml.Unmarshal(data, ptr); err != nil {
		fmt.Println("Fichier config erroné : ", err)
		return err
	}
	return err
}

// Surchare la config avec des var d'env éventuelles
func loadEnvVars(cfg *Config) {
	walkObjEnv(reflect.ValueOf(cfg).Elem(), "RP")
}

// Traite un objet structure
func walkObjEnv(v reflect.Value, prefix string) {

	// comence par une structure
	if v.Kind() != reflect.Struct {
		fmt.Println("Wrong cfg object")
		return
	}
	t := v.Type()

	// Pour chaque champ
	for i := range v.NumField() {

		field := t.Field(i)
		value := v.Field(i)

		// Ignorer les champs non exportés
		if !value.CanSet() {
			fmt.Println("Wrong cfg on ", field.Name)
			continue
		}
		// nom de champ Prefixé
		name := strings.ToUpper(field.Name)
		if prefix != "" {
			name = prefix + "_" + name
		}
		// Chacun
		walkEltEnv(value, name)
	}
}

// Traite une valeur
func walkEltEnv(value reflect.Value, name string) {

	switch value.Kind() {

	// sous structure
	case reflect.Struct:
		walkObjEnv(value, name)

	// liste, ou map
	case reflect.Slice, reflect.Array:
		for i := 0; i < value.Len(); i++ {
			walkEltEnv(value.Index(i), fmt.Sprintf("%s_%d", name, i))
		}
	// Valeur simple
	default:
		// fmt.Println(name)
		// Cherche si cette var d'env existe
		if ve, ok := os.LookupEnv(name); ok {
			// Range sa valeur dans la config
			if err := setScalar(value, ve); err != nil {
				fmt.Printf("Env cfg error on  %s: %v\n", name, err)
			}
		}
	}
}

// Convertit une string d'env vers le type Go du champ.
func setScalar(v reflect.Value, s string) error {

	switch v.Kind() {

	case reflect.String:
		v.SetString(s)

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(s, 10, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetInt(n)

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(s, 10, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetUint(n)

	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(s, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetFloat(f)

	case reflect.Bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		v.SetBool(b)

	default:
		return fmt.Errorf("Type non supporté: %s", v.Kind())
	}
	return nil
}
