# Dépenses

Une app personnelle en Go, templ, HTMX et SQLite. Elle crée les dépenses à la main ou à partir d’un reçu (JPEG, PNG, WebP ou PDF, jusqu’à 12 Mo). Le tableau Transactions affiche les dépenses par mois, année et catégorie, ainsi que les commerçants chez qui les achats se répètent. Les montants sont en dollars canadiens.

## Essayer sur Windows 11

Décompresse le ZIP (Windows 11 x64), ouvre PowerShell dans le dossier extrait et lance :

```powershell
.\depenses.exe
```

Ouvre [http://localhost:3000](http://localhost:3000). La saisie manuelle et l’ajout de pièces jointes fonctionnent sans clé. Pour activer le scan, arrête le serveur avec Ctrl+C, puis crée le fichier de configuration :

```powershell
Copy-Item .env.example .env
notepad .env
```

Renseigne `OPENAI_API_KEY`, enregistre et relance l’exécutable. Le backend envoie le reçu à l’API OpenAI, récupère la proposition et te laisse la vérifier avant l’enregistrement. Si l’analyse échoue, le reçu reste joint au formulaire. Le modèle est réglable via `OPENAI_MODEL`.

Pour démarrer ou compiler depuis le code source, installe Go 1.25 ou plus récent, puis exécute `go run .` ou `go build .` dans ce même dossier. Aucun runtime JavaScript, compilateur C ou Docker n’est nécessaire. Après avoir modifié `views.templ`, régénère les vues :

```sh
go run github.com/a-h/templ/cmd/templ@v0.3.977 generate
```

## Données et calculs

- SQLite et les reçus sont dans `./data` par défaut. Pour sauvegarder, arrête l’app et copie le dossier. Garde le dossier de données actif sur un disque local.
- L’analyse propose une catégorie pour le reçu entier. Sans catégorie proposée, la dépense est classée dans **Autre**. Dans **Lignes**, tu peux reclasser des montants. Le solde reste dans la catégorie du reçu.
- La moyenne utilise jusqu’aux douze derniers mois complets depuis le début de l’historique. Le mois en cours et le premier mois s’il est partiel sont omis. Les mois vides dans la période comptent à zéro. Le total des douze derniers mois s’affiche dès que douze mois complets sont disponibles.

## Passer sur Debian

Compile le binaire sur Debian avec `go build -o depenses .`. Lance-le avec systemd sous un compte de service dédié. Utilise un répertoire de données persistant accessible à ce compte. Par exemple, si le binaire est dans `/opt/depenses` et que l’utilisateur de service `depenses` existe :

```ini
[Unit]
Description=Dépenses
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=depenses
WorkingDirectory=/opt/depenses
ExecStart=/opt/depenses/depenses
StateDirectory=depenses
Environment=APP_ADDR=127.0.0.1:3000
Environment=APP_DATA_DIR=/var/lib/depenses
Environment=OPENAI_MODEL=gpt-6-luna
Environment=APP_TAILSCALE_LOGIN=ton-identifiant-tailscale@example.com
LoadCredential=openai_api_key:/etc/depenses/openai_api_key
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

Place la clé seule dans `/etc/depenses/openai_api_key`, lisible par root seulement. Si tu veux garder la saisie manuelle sans analyse, omets la ligne `LoadCredential`. Configure Tailscale Serve sur le Debian pour relayer l’adresse HTTPS privée à `http://127.0.0.1:3000`. Utilise ton identifiant exact, tel que fourni par Tailscale Serve. Avec ce réglage, une requête directe sur localhost sans identité Tailscale est refusée. Après le premier accès HTTPS depuis le Pixel ou Windows, utilise l’option d’installation de Chrome ou Edge, ou mets la page en favori. Capture la photo avec le bouton de l’app. Les données restent sur le serveur et l’app requiert une connexion.
# depenses
