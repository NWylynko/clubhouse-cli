package starter

var Languages = []Language{
	{Key: "node", Label: "JavaScript / TypeScript (Node)"},
	{Key: "bun", Label: "Bun"},
	{Key: "python", Label: "Python"},
	{Key: "go", Label: "Go"},
	{Key: "php", Label: "PHP"},
	{Key: "ruby", Label: "Ruby"},
	{Key: "static", Label: "Static HTML/CSS/JS"},
}

var (
	node     = []string{"node", "npm"}
	bun      = []string{"bun"}
	python   = []string{"python3"}
	golang   = []string{"go"}
	php      = []string{"php"}
	composer = []string{"php", "composer"}
	rails    = []string{"ruby", "gem", "bundle"}
	ruby     = []string{"ruby", "bundle"}
)

var Registry = []Starter{
	{ID: "nextjs", Lang: "node", Label: "Next.js", Needs: node},
	{ID: "vite-react", Lang: "node", Label: "Vite + React", Needs: node},
	{ID: "vite-vue", Lang: "node", Label: "Vite + Vue", Needs: node},
	{ID: "sveltekit", Lang: "node", Label: "SvelteKit", Needs: node},
	{ID: "astro", Lang: "node", Label: "Astro", Needs: node},
	{ID: "nuxt", Lang: "node", Label: "Nuxt", Needs: node},
	{ID: "react-router", Lang: "node", Label: "React Router (Remix)", Hint: "React Router v7 in framework mode, the successor to Remix", Needs: node},
	{ID: "express", Lang: "node", Label: "Express", Needs: node},
	{ID: "hono", Lang: "node", Label: "Hono", Hint: "Hono on Node", Needs: node},
	{ID: "nestjs", Lang: "node", Label: "NestJS", Needs: node},
	{ID: "node", Lang: "node", Label: "just Node", Hint: "plain Node with node:http and no framework", Needs: node},

	{ID: "bun-hono", Lang: "bun", Label: "Hono on Bun", Needs: bun},
	{ID: "bun", Lang: "bun", Label: "just Bun", Hint: "plain Bun with Bun.serve and no framework", Needs: bun},

	{ID: "fastapi", Lang: "python", Label: "FastAPI", Needs: python},
	{ID: "django", Lang: "python", Label: "Django", Needs: python},
	{ID: "flask", Lang: "python", Label: "Flask", Needs: python},
	{ID: "python", Lang: "python", Label: "just Python", Hint: "plain Python with the standard library and no framework", Needs: python},

	{ID: "go-nethttp", Lang: "go", Label: "net/http", Hint: "the standard library net/http server and no framework", Needs: golang},
	{ID: "gin", Lang: "go", Label: "Gin", Needs: golang},
	{ID: "echo", Lang: "go", Label: "Echo", Needs: golang},
	{ID: "go", Lang: "go", Label: "just a Go module", Hint: "a plain Go module with a main package", Needs: golang},

	{ID: "laravel", Lang: "php", Label: "Laravel", Needs: composer},
	{ID: "symfony", Lang: "php", Label: "Symfony", Needs: composer},
	{ID: "php", Lang: "php", Label: "just PHP", Hint: "plain PHP served by PHP's built-in server, no framework", Needs: php},

	{ID: "rails", Lang: "ruby", Label: "Rails", Needs: rails},
	{ID: "sinatra", Lang: "ruby", Label: "Sinatra", Needs: ruby},

	{ID: "static", Lang: "static", Label: "plain HTML/CSS/JS", Hint: "plain HTML, CSS and JavaScript files with no build step, served by a simple static file server"},
}
